package network

// Firewall allowlist entries: domain, wildcard domain, URL, IP or CIDR,
// each with optional :PORT[/tcp|udp]. Enforcement is host-side nftables
// (per-VM chain, see vm_firewall.go) plus a host-side DNS filter
// (dns_filter.go) that only answers allowlisted names and admits the
// returned IPs into the VM's nft set with a TTL. URL paths are NOT
// enforced (L3/L4 only): https://api.openai.com/v1 means
// api.openai.com:443.

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// AllowEntry is one parsed allow_out / allow_in entry.
type AllowEntry struct {
	Raw      string
	Host     string // domain (may start "*."), IP, or CIDR
	Domain   bool
	Wildcard bool
	CIDR     string // set when Host is IP/CIDR
	Port     int    // 0 = any port
	Proto    string // tcp|udp, "" = any (tcp when Port set via URL)
}

// ParseAllowEntry parses one allowlist entry:
//
//	api.openai.com:443        domain + port
//	*.example.com:443         wildcard subdomain (not the apex)
//	https://api.openai.com/v1 URL -> host:443, path ignored (not enforced)
//	http://example.com        URL -> host:80
//	1.1.1.1/32:443/tcp        CIDR + port/proto
//	10.0.0.0/8:8080           CIDR + port
//	example.com               domain, any port
func ParseAllowEntry(spec string) (AllowEntry, error) {
	raw := strings.TrimSpace(spec)
	if raw == "" {
		return AllowEntry{}, errs.Fail(errs.ExitUsage, "empty firewall allow entry")
	}
	e := AllowEntry{Raw: raw}
	hostPart := raw
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return AllowEntry{}, errs.Fail(errs.ExitUsage, "invalid firewall allow URL %q", spec)
		}
		hostPart = u.Hostname()
		switch u.Scheme {
		case "https":
			e.Port, e.Proto = 443, "tcp"
		case "http":
			e.Port, e.Proto = 80, "tcp"
		default:
			return AllowEntry{}, errs.Fail(errs.ExitUsage, "invalid firewall allow URL scheme %q in %q (http|https)", u.Scheme, spec)
		}
		if p := u.Port(); p != "" {
			port, err := strconv.Atoi(p)
			if err != nil || port < 1 || port > 65535 {
				return AllowEntry{}, errs.Fail(errs.ExitUsage, "invalid port in firewall allow entry %q", spec)
			}
			e.Port = port
		}
	} else {
		// Split optional /proto, then optional :port. CIDR contains "/"
		// too, so only treat a trailing /tcp|/udp as protocol.
		rest := raw
		for _, pr := range []string{"/tcp", "/udp"} {
			if strings.HasSuffix(rest, pr) {
				e.Proto = strings.TrimPrefix(pr, "/")
				rest = strings.TrimSuffix(rest, pr)
				break
			}
		}
		if i := strings.LastIndex(rest, ":"); i >= 0 {
			portStr := rest[i+1:]
			if port, err := strconv.Atoi(portStr); err == nil {
				if port < 1 || port > 65535 {
					return AllowEntry{}, errs.Fail(errs.ExitUsage, "invalid port %q in firewall allow entry %q", portStr, spec)
				}
				e.Port = port
				rest = rest[:i]
			}
		}
		hostPart = rest
	}
	e.Host = strings.ToLower(strings.TrimSuffix(hostPart, "."))
	// IP / CIDR?
	if _, ipnet, err := net.ParseCIDR(e.Host); err == nil && ipnet.IP.To4() != nil {
		e.CIDR = ipnet.String()
		return e, nil
	}
	if ip := net.ParseIP(e.Host); ip != nil && ip.To4() != nil {
		e.CIDR = ip.String() + "/32"
		return e, nil
	}
	// Domain?
	name := e.Host
	if strings.HasPrefix(name, "*.") {
		e.Wildcard = true
		name = strings.TrimPrefix(name, "*.")
	}
	if !validDomain(name) {
		return AllowEntry{}, errs.Fail(errs.ExitUsage,
			"invalid firewall allow entry %q (want domain[:port], *.domain[:port], https://host[/path], or CIDR[:port[/tcp|udp]])", spec)
	}
	e.Domain = true
	return e, nil
}

func validDomain(name string) bool {
	if len(name) < 3 || len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// ValidateAllowEntries parses every entry, returning the first error.
func ValidateAllowEntries(specs []string) ([]AllowEntry, error) {
	out := make([]AllowEntry, 0, len(specs))
	for _, s := range specs {
		e, err := ParseAllowEntry(s)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// DomainAllowed reports whether a DNS name matches a domain entry.
// Exact entries match only themselves; *.example.com matches any
// subdomain (a.example.com, a.b.example.com) but not example.com.
func DomainAllowed(name string, entries []AllowEntry) bool {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	for _, e := range entries {
		if !e.Domain {
			continue
		}
		if e.Wildcard {
			base := strings.TrimPrefix(e.Host, "*.")
			if strings.HasSuffix(name, "."+base) {
				return true
			}
			continue
		}
		if name == e.Host {
			return true
		}
	}
	return false
}

// HasDomainEntries reports whether any entry needs DNS filtering.
func HasDomainEntries(entries []AllowEntry) bool {
	for _, e := range entries {
		if e.Domain {
			return true
		}
	}
	return false
}

// AlwaysDeniedDestination reports destinations no allowlist can open:
// loopback and the cloud metadata address. RFC1918/LAN is denied by
// default in the nft script but an explicit allow entry wins there.
func AlwaysDeniedDestination(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() {
		return true
	}
	return ip.String() == "169.254.169.254"
}

// FirewallSummary is the human one-liner shown in build/run output so
// deny-by-default is visible, never implicit.
func FirewallSummary(outbound string, allowOut, allowIn []string) string {
	if outbound == "nat" {
		return "firewall: outbound OPEN (networking.firewall mode: allow-all explicitly set), inbound deny except published ports"
	}
	out := "deny — no allow_out baked; apt/apk/pip/npm updates will fail until allow_out is added"
	if len(allowOut) > 0 {
		out = "deny except allow_out: " + strings.Join(allowOut, ", ")
	}
	in := "deny"
	if len(allowIn) > 0 {
		in = "deny except allow_in: " + strings.Join(allowIn, ", ")
	}
	return fmt.Sprintf("firewall: default deny (in: %s, out: %s)", in, out)
}

// WideningEntries returns requested allow entries NOT covered by the
// allowed set (image policy). Empty result = requested only narrows.
func WideningEntries(requested, allowed []string) []string {
	allowEntries, _ := ValidateAllowEntries(allowed)
	var out []string
	for _, spec := range requested {
		e, err := ParseAllowEntry(spec)
		if err != nil {
			out = append(out, spec)
			continue
		}
		covered := false
		for _, a := range allowEntries {
			if entryCovers(a, e) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, spec)
		}
	}
	return out
}

func entryCovers(allow, req AllowEntry) bool {
	if allow.Port != 0 && allow.Port != req.Port {
		return false
	}
	if allow.Proto != "" && req.Proto != "" && allow.Proto != req.Proto {
		return false
	}
	if allow.CIDR != "" && req.CIDR != "" {
		_, allowNet, err1 := net.ParseCIDR(allow.CIDR)
		reqIP, reqNet, err2 := net.ParseCIDR(req.CIDR)
		if err1 != nil || err2 != nil {
			return false
		}
		// req network fully inside allow network: first+last addr.
		last := make(net.IP, 4)
		ip4 := reqNet.IP.To4()
		for i := 0; i < 4; i++ {
			last[i] = ip4[i] | ^reqNet.Mask[i]
		}
		return allowNet.Contains(reqIP) && allowNet.Contains(last)
	}
	if allow.Domain && req.Domain {
		if allow.Wildcard {
			return DomainAllowed(strings.TrimPrefix(req.Host, "*."), []AllowEntry{allow}) ||
				req.Host == allow.Host
		}
		return allow.Host == req.Host && !req.Wildcard
	}
	return false
}
