package network

// Host-side DNS filter for domain allowlisting. One small resolver
// process (spawned detached by the first VM supervisor that needs it,
// `koto __firewall-dns`) listens on each bridge gateway :53 via
// per-gateway sockets? No: it binds 0.0.0.0:53 and identifies the VM
// by source IP from $KOTO_HOME/firewall/*.json, re-read per query so
// VM start/stop needs no daemon restart. It answers ONLY allowlisted
// names (exact + wildcard), forwards those to the upstream resolver,
// and admits returned A-record IPs into the VM's nft timeout set
// (port-scoped from the matching allow entries). Everything else gets
// REFUSED and an audit line in $KOTO_HOME/firewall/dns-audit.log.
// Guest root cannot bypass it: nft only allows DNS to the gateway,
// and egress to non-admitted IPs is dropped host-side.
//
// Limits (documented, not hidden): CDN IP sharing means an admitted
// IP may serve other names on the same port; TTL bounds admission;
// DNS query names for allowed domains are visible upstream.

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

var dnsUpstream = "1.1.1.1:53"

// DNSFilterNeededFor reports whether any persisted VM firewall config
// needs the DNS filter daemon: domain allow_out entries (names must be
// resolved + admitted at query time) or allow-all/nat outbound (guest
// DNS is forced to the gateway filter, which answers open). Deny and
// IP/CIDR-only allowlists need no daemon: nft drops or statically
// allows their traffic, and spawning one only produced a spurious
// "daemon failed" warning on hosts where :53 could not be bound.
func DNSFilterNeededFor(configs []VMFirewallConfig) bool {
	for _, cfg := range configs {
		if cfg.Outbound == "nat" {
			return true
		}
		entries, err := ValidateAllowEntries(cfg.AllowOut)
		if err == nil && HasDomainEntries(entries) {
			return true
		}
	}
	return false
}

// DNSFilterNeeded is DNSFilterNeededFor over the persisted per-VM
// firewall configs (ApplyVMFirewall writes the starting VM's config
// before the supervisor asks, so it is included).
func DNSFilterNeeded() bool { return DNSFilterNeededFor(loadFirewallConfigs()) }

// DNSDecision is the pure filter decision, unit-tested.
func DNSDecision(clientIP, qname string, configs []VMFirewallConfig) (cfg *VMFirewallConfig, allowed bool) {
	for i := range configs {
		if configs[i].GuestIP != clientIP {
			continue
		}
		if configs[i].Outbound == "nat" {
			return &configs[i], true // explicit allow-all: DNS open, still audited
		}
		entries, err := ValidateAllowEntries(configs[i].AllowOut)
		if err != nil {
			return &configs[i], false
		}
		return &configs[i], DomainAllowed(qname, entries)
	}
	return nil, false
}

func loadFirewallConfigs() []VMFirewallConfig {
	var out []VMFirewallConfig
	entries, _ := os.ReadDir(state.StatePath("firewall"))
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var cfg VMFirewallConfig
		if util.ReadJSON(filepath.Join(state.StatePath("firewall"), e.Name()), &cfg) == nil && cfg.GuestIP != "" {
			out = append(out, cfg)
		}
	}
	return out
}

func dnsAudit(format string, args ...any) {
	_ = os.MkdirAll(state.StatePath("firewall"), 0o700)
	f, err := os.OpenFile(state.StatePath("firewall", "dns-audit.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// parseDNSQuestion extracts qname/qtype from a DNS query packet.
func parseDNSQuestion(pkt []byte) (name string, qtype uint16, ok bool) {
	if len(pkt) < 12 {
		return "", 0, false
	}
	qd := binary.BigEndian.Uint16(pkt[4:6])
	if qd < 1 {
		return "", 0, false
	}
	off := 12
	var labels []string
	for off < len(pkt) {
		l := int(pkt[off])
		off++
		if l == 0 {
			break
		}
		if l > 63 || off+l > len(pkt) {
			return "", 0, false
		}
		labels = append(labels, string(pkt[off:off+l]))
		off += l
	}
	if off+4 > len(pkt) || len(labels) == 0 {
		return "", 0, false
	}
	return strings.Join(labels, "."), binary.BigEndian.Uint16(pkt[off : off+2]), true
}

// parseDNSAnswersA extracts A-record IPs + min TTL from a response.
func parseDNSAnswersA(pkt []byte) (ips []net.IP, ttl uint32) {
	if len(pkt) < 12 {
		return nil, 0
	}
	qd := int(binary.BigEndian.Uint16(pkt[4:6]))
	an := int(binary.BigEndian.Uint16(pkt[6:8]))
	off := 12
	skipName := func() bool {
		for off < len(pkt) {
			l := int(pkt[off])
			if l&0xC0 == 0xC0 {
				off += 2
				return true
			}
			off++
			if l == 0 {
				return true
			}
			off += l
		}
		return false
	}
	for i := 0; i < qd; i++ {
		if !skipName() || off+4 > len(pkt) {
			return ips, ttl
		}
		off += 4
	}
	ttl = 300
	for i := 0; i < an; i++ {
		if !skipName() || off+10 > len(pkt) {
			break
		}
		typ := binary.BigEndian.Uint16(pkt[off : off+2])
		rttl := binary.BigEndian.Uint32(pkt[off+4 : off+8])
		rdlen := int(binary.BigEndian.Uint16(pkt[off+8 : off+10]))
		off += 10
		if off+rdlen > len(pkt) {
			break
		}
		if typ == 1 && rdlen == 4 {
			ip := net.IPv4(pkt[off], pkt[off+1], pkt[off+2], pkt[off+3])
			if !AlwaysDeniedDestination(ip) {
				ips = append(ips, ip)
				if rttl > 0 && rttl < ttl {
					ttl = rttl
				}
			}
		}
		off += rdlen
	}
	if ttl < 30 {
		ttl = 30
	}
	if ttl > 3600 {
		ttl = 3600
	}
	return ips, ttl
}

func dnsRefused(query []byte) []byte {
	if len(query) < 12 {
		return nil
	}
	resp := make([]byte, len(query))
	copy(resp, query)
	resp[2] = 0x81 // QR + RD
	resp[3] = 0x85 // RA + REFUSED (5)
	resp[6], resp[7] = 0, 0
	resp[8], resp[9], resp[10], resp[11] = 0, 0, 0, 0
	return resp
}

// admitDomainIPs adds resolved IPs to the VM nft set, port-scoped to
// the allow entries matching qname (any-port entry admits 443+80? No:
// any-port admits the entry port set {0} is invalid in nft service
// set, so any-port domain entries admit 1-65535 via two elements is
// wrong; instead any-port entries are rendered as resolved /32 rules
// at apply time and here admit 443 and 80 only, documented).
func admitDomainIPs(cfg *VMFirewallConfig, qname string, ips []net.IP, ttl uint32) {
	entries, _ := ValidateAllowEntries(cfg.AllowOut)
	ports := map[int]bool{}
	for _, e := range entries {
		if e.Domain && DomainAllowed(qname, []AllowEntry{e}) {
			if e.Port > 0 {
				ports[e.Port] = true
			} else {
				ports[443], ports[80] = true, true
			}
		}
	}
	set := vmAllowSetName(cfg.VMName)
	for _, ip := range ips {
		for port := range ports {
			elem := fmt.Sprintf("{ %s . %d timeout %ds }", ip, port, ttl)
			_ = util.RunTool("nft", "add", "element", "inet", "koto", set, elem)
		}
	}
}

// RunDNSFilter is the `koto __firewall-dns` daemon loop (UDP :53).
// Binding 0.0.0.0:53 is safe here because nft input policy only lets
// guest bridges reach the gateway address, and unknown clients are
// REFUSED; host-local clients are not served (loopback refused).
func RunDNSFilter() error {
	pc, err := net.ListenPacket("udp", ":53")
	if err != nil {
		return err
	}
	defer pc.Close()
	buf := make([]byte, 4096)
	for {
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			return err
		}
		query := append([]byte(nil), buf[:n]...)
		go handleDNSQuery(pc, addr, query)
	}
}

func handleDNSQuery(pc net.PacketConn, addr net.Addr, query []byte) {
	udpAddr, _ := addr.(*net.UDPAddr)
	clientIP := ""
	if udpAddr != nil {
		clientIP = udpAddr.IP.String()
	}
	qname, _, ok := parseDNSQuestion(query)
	if !ok || clientIP == "127.0.0.1" {
		return
	}
	cfg, allowed := DNSDecision(clientIP, qname, loadFirewallConfigs())
	if !allowed {
		dnsAudit("DENY dns vm=%v client=%s qname=%s", vmNameOf(cfg), clientIP, qname)
		if resp := dnsRefused(query); resp != nil {
			_, _ = pc.WriteTo(resp, addr)
		}
		return
	}
	up, err := net.DialTimeout("udp", dnsUpstream, 5*time.Second)
	if err != nil {
		return
	}
	defer up.Close()
	_ = up.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := up.Write(query); err != nil {
		return
	}
	respBuf := make([]byte, 4096)
	m, err := up.Read(respBuf)
	if err != nil {
		return
	}
	resp := respBuf[:m]
	ips, ttl := parseDNSAnswersA(resp)
	admitDomainIPs(cfg, qname, ips, ttl)
	dnsAudit("ALLOW dns vm=%s client=%s qname=%s ips=%v ttl=%d", cfg.VMName, clientIP, qname, ips, ttl)
	_, _ = pc.WriteTo(resp, addr)
}

func vmNameOf(cfg *VMFirewallConfig) string {
	if cfg == nil {
		return "unknown"
	}
	return cfg.VMName
}
