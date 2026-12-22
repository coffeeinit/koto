package network

// Per-VM firewall: one nftables chain + one timeout set per VM, keyed
// by guest IP, rebuilt (flushed + rewritten) on every VM start so a
// reboot can never lose or inherit another VM's policy. This replaces
// the old shared per-subnet policy for VM traffic: siblings on one
// bridge cannot rewrite each other's rules.
//
// Default posture (AI-agent safe): inbound deny, outbound deny.
// Nothing goes out automatically. Open egress requires the user to
// write egress: nat explicitly. Published ports (-p, DNAT) and
// established/related return traffic are the only implicit allows.
// Loopback, host-local and 169.254.169.254 are always denied;
// RFC1918/LAN is denied unless an allow entry explicitly covers it.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// VMFirewallPolicy is one VM's effective firewall policy.
type VMFirewallPolicy struct {
	VMName           string
	GuestIP          string
	Gateway          string
	Bridge           string
	Outbound         string // nat|none|restricted ("" = none, deny-default)
	AllowOut         []string
	AllowIn          []string
	DenyOut          []string
	InboundDefault   string // deny|allow ("" = deny)
	IsolateLocalhost bool
}

// lookupIP is injectable for tests.
var lookupIP = net.LookupIP

// Domain allowlists repeat across replicas of one agent type:
// 100 python agents all allow pypi.org. Cache resolutions for a
// minute so VM starts do not each pay a DNS lookup (measured:
// 1000 script builds with uncached lookups took >5s in a sandbox,
// ~ms with the cache). The DNS filter still admits fresh IPs at
// query time; this cache only seeds the static rules.
var (
	lookupCacheMu sync.Mutex
	lookupCache   = map[string]lookupCacheEntry{}
)

type lookupCacheEntry struct {
	ips []net.IP
	at  time.Time
}

func cachedLookupIP(host string) ([]net.IP, error) {
	lookupCacheMu.Lock()
	if e, ok := lookupCache[host]; ok && time.Since(e.at) < time.Minute {
		lookupCacheMu.Unlock()
		return e.ips, nil
	}
	lookupCacheMu.Unlock()
	ips, err := lookupIP(host)
	if err == nil {
		lookupCacheMu.Lock()
		lookupCache[host] = lookupCacheEntry{ips: ips, at: time.Now()}
		lookupCacheMu.Unlock()
	}
	return ips, err
}

func vmChainName(vmName string) string {
	s := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			return r
		}
		return '_'
	}, vmName)
	if len(s) > 24 {
		// Truncation alone collides: two long names sharing a
		// 24-char prefix would share one chain and overwrite each
		// other's policy. A hash suffix keeps them distinct.
		sum := sha256.Sum256([]byte(vmName))
		s = s[:17] + "_" + hex.EncodeToString(sum[:])[:6]
	}
	return "kv_" + s
}

func vmAllowSetName(vmName string) string { return vmChainName(vmName) + "_allow" }

// EffectiveVMOutbound: empty means deny. Open egress is opt-in only.
func EffectiveVMOutbound(p VMFirewallPolicy) string {
	switch p.Outbound {
	case "nat":
		return "nat"
	case "restricted":
		return "restricted"
	default:
		if len(p.AllowOut) > 0 {
			return "restricted"
		}
		return "none"
	}
}

// BuildVMFirewallScript renders the per-VM nft script. Exact-domain
// allow entries are resolved host-side now (and refreshed by the DNS
// filter as the guest resolves them); wildcard domains are admitted
// only through the DNS filter set. Resolution failure for an exact
// domain is not fatal here: the DNS filter will admit IPs when the
// guest actually resolves the name.
func BuildVMFirewallScript(p VMFirewallPolicy) (string, error) {
	if net.ParseIP(p.GuestIP) == nil {
		return "", errs.Fail(errs.ExitUsage, "vm firewall: invalid guest IP %q", p.GuestIP)
	}
	allowOut, err := ValidateAllowEntries(p.AllowOut)
	if err != nil {
		return "", err
	}
	allowIn, err := ValidateAllowEntries(p.AllowIn)
	if err != nil {
		return "", err
	}
	chain := vmChainName(p.VMName)
	set := vmAllowSetName(p.VMName)
	var b strings.Builder
	fmt.Fprintf(&b, "add chain inet koto %s\nflush chain inet koto %s\n", chain, chain)
	fmt.Fprintf(&b, "add set inet koto %s { type ipv4_addr . inet_service; flags timeout; }\n", set)
	rule := func(format string, args ...any) {
		fmt.Fprintf(&b, "add rule inet koto %s %s\n", chain, fmt.Sprintf(format, args...))
	}
	rule("ct state established,related accept")
	// Always denied, allowlist cannot open these.
	rule("ip saddr %s ip daddr 127.0.0.0/8 limit rate 30/minute log prefix \"koto-fw-deny-out %s \" drop comment \"koto-fw-loopback\"", p.GuestIP, p.VMName)
	rule("ip saddr %s ip daddr 169.254.169.254/32 limit rate 30/minute log prefix \"koto-fw-deny-out %s \" drop comment \"koto-fw-metadata\"", p.GuestIP, p.VMName)
	if p.IsolateLocalhost {
		rule("ip saddr %s fib daddr type local limit rate 30/minute log prefix \"koto-fw-deny-out %s \" drop comment \"koto-fw-host-local\"", p.GuestIP, p.VMName)
	}
	// DNS only to the host-side filter on the gateway, always (not
	// only domain allowlists): IP-only/deny VMs get REFUSED + an
	// audit line instead of silent timeout. Direct DNS elsewhere
	// falls to the final drop (DoH/DoT likewise).
	if p.Gateway != "" {
		rule("ip saddr %s ip daddr %s udp dport 53 accept comment \"koto-fw-dns-filter\"", p.GuestIP, p.Gateway)
		rule("ip saddr %s ip daddr %s tcp dport 53 accept comment \"koto-fw-dns-filter\"", p.GuestIP, p.Gateway)
	}
	// Explicit outbound deny wins over allow.
	for _, spec := range p.DenyOut {
		e, err := ParseAllowEntry(spec)
		if err != nil {
			return "", err
		}
		if e.CIDR != "" {
			rule("ip saddr %s ip daddr %s %sdrop comment \"koto-fw-deny-out\"", p.GuestIP, e.CIDR, portMatch(e))
		}
	}
	outbound := EffectiveVMOutbound(p)
	if outbound == "restricted" {
		// IPs admitted by the DNS filter (domain + wildcard), port-scoped.
		rule("ip saddr %s ip daddr . tcp dport @%s accept comment \"koto-fw-allow-domain\"", p.GuestIP, set)
		rule("ip saddr %s ip daddr . udp dport @%s accept comment \"koto-fw-allow-domain\"", p.GuestIP, set)
		for _, e := range allowOut {
			if e.CIDR != "" {
				rule("ip saddr %s ip daddr %s %saccept comment \"koto-fw-allow-out\"", p.GuestIP, e.CIDR, portMatch(e))
				continue
			}
			if e.Domain && !e.Wildcard {
				if ips, lerr := cachedLookupIP(e.Host); lerr == nil {
					for _, ip := range ips {
						if ip4 := ip.To4(); ip4 != nil && !AlwaysDeniedDestination(ip4) {
							rule("ip saddr %s ip daddr %s/32 %saccept comment \"koto-fw-allow-out-domain\"", p.GuestIP, ip4, portMatch(e))
						}
					}
				}
			}
		}
	}
	// Inbound: published ports (DNAT) + explicit allow_in.
	rule("ip daddr %s ct status dnat accept comment \"koto-fw-published\"", p.GuestIP)
	for _, e := range allowIn {
		if e.CIDR != "" {
			rule("ip saddr %s ip daddr %s %saccept comment \"koto-fw-allow-in\"", e.CIDR, p.GuestIP, portMatch(e))
		}
		// Domain allow_in cannot be enforced by source IP reliably;
		// it is validated but only CIDR/IP allow_in renders rules.
	}
	// LAN/RFC1918 denied unless an allow rule above already accepted.
	for _, lan := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16"} {
		rule("ip saddr %s ip daddr %s limit rate 30/minute log prefix \"koto-fw-deny-out %s \" drop comment \"koto-fw-lan-deny\"", p.GuestIP, lan, p.VMName)
	}
	if outbound == "nat" {
		rule("ip saddr %s accept comment \"koto-fw-egress-nat-explicit\"", p.GuestIP)
	}
	if p.InboundDefault == "allow" {
		rule("ip daddr %s accept comment \"koto-fw-inbound-allow-explicit\"", p.GuestIP)
	}
	// Final deny both ways, audited to the host kernel log.
	rule("ip saddr %s limit rate 30/minute log prefix \"koto-fw-deny-out %s \" drop", p.GuestIP, p.VMName)
	rule("ip saddr %s drop comment \"koto-fw-default-deny-out\"", p.GuestIP)
	rule("ip daddr %s limit rate 30/minute log prefix \"koto-fw-deny-in %s \" drop", p.GuestIP, p.VMName)
	rule("ip daddr %s drop comment \"koto-fw-default-deny-in\"", p.GuestIP)
	return b.String(), nil
}

func portMatch(e AllowEntry) string {
	if e.Port == 0 {
		return ""
	}
	proto := e.Proto
	if proto == "" {
		proto = "tcp"
	}
	return fmt.Sprintf("%s dport %d ", proto, e.Port)
}

// FirewallConfigPath is the per-VM DNS-filter config the resolver reads.
func FirewallConfigPath(vmName string) string {
	return state.StatePath("firewall", vmName+".json")
}

// VMFirewallConfig is persisted for the DNS filter daemon.
type VMFirewallConfig struct {
	VMName   string   `json:"vm"`
	GuestIP  string   `json:"guest_ip"`
	Gateway  string   `json:"gateway"`
	AllowOut []string `json:"allow_out,omitempty"`
	Outbound string   `json:"outbound"`
}

// ApplyVMFirewall (re)builds the per-VM chain/set and jump rules.
// Called on every VM start: reboot-safe, idempotent.
func ApplyVMFirewall(p VMFirewallPolicy) error {
	if err := util.RequireRoot("vm firewall"); err != nil {
		return err
	}
	script, err := BuildVMFirewallScript(p)
	if err != nil {
		return err
	}
	if err := util.RunToolIn(script, "nft", "-f", "-"); err != nil {
		return err
	}
	chain := vmChainName(p.VMName)
	comment := `"koto-vm-fw-` + p.VMName + `"`
	for _, hook := range []struct{ chain, match string }{
		{"forward", "ip saddr " + p.GuestIP},
		{"forward", "ip daddr " + p.GuestIP},
		{"input", "ip saddr " + p.GuestIP},
	} {
		out, _ := util.RunToolOut("nft", "list", "chain", "inet", "koto", hook.chain)
		if !strings.Contains(out, hook.match+" jump "+chain) {
			// insert at head so per-VM policy wins over shared chains
			args := append([]string{"insert", "rule", "inet", "koto", hook.chain},
				strings.Fields(hook.match)...)
			args = append(args, "jump", chain, "comment", strings.Trim(comment, `"`))
			if err := util.RunTool("nft", args...); err != nil {
				return err
			}
		}
	}
	cfg := VMFirewallConfig{VMName: p.VMName, GuestIP: p.GuestIP, Gateway: p.Gateway,
		AllowOut: p.AllowOut, Outbound: EffectiveVMOutbound(p)}
	if err := os.MkdirAll(filepath.Dir(FirewallConfigPath(p.VMName)), 0o700); err != nil {
		return err
	}
	data, _ := json.Marshal(cfg)
	return os.WriteFile(FirewallConfigPath(p.VMName), data, 0o600)
}

// RemoveVMFirewall deletes jumps, chain, set and DNS config. Best-effort.
func RemoveVMFirewall(vmName, guestIP string) {
	chain := vmChainName(vmName)
	for _, hook := range []string{"forward", "input"} {
		out, err := util.RunToolOut("nft", "-a", "list", "chain", "inet", "koto", hook)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "jump "+chain) {
				if m := nftHandleRe.FindStringSubmatch(line); m != nil {
					_ = util.RunTool("nft", "delete", "rule", "inet", "koto", hook, "handle", m[1])
				}
			}
		}
	}
	_ = util.RunTool("nft", "delete", "chain", "inet", "koto", chain)
	_ = util.RunTool("nft", "delete", "set", "inet", "koto", vmAllowSetName(vmName))
	_ = os.Remove(FirewallConfigPath(vmName))
}
