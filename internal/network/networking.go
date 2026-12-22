package network

// Canonical koto.yml networking schema:
//
//	networking:
//	  mode: deny        # deny | allowlist | allow-all
//	  allow_out: ["pypi.org:443"]
//	  allow_in: ["10.0.0.0/8:8080"]
//
// Koto does not implement its own networking primitive. Firecracker
// provides the microVM net interface (TAP backend); host Linux
// provides TAP/bridge/nftables/DNS. This package only translates the
// user's domain/IP allowlists into those existing host mechanisms
// (DNS filter + per-VM nftables IP rules). Firecracker itself does
// no traffic filtering and has no domain allowlist.

import (
	"fmt"
	"strings"

	"github.com/coffeeinit/koto/internal/yamlx"
)

// Networking modes.
const (
	NetworkingDeny      = "deny"
	NetworkingAllowlist = "allowlist"
	NetworkingAllowAll  = "allow-all"
)

// Networking is the parsed networking: block.
type Networking struct {
	Mode     string
	AllowOut []string
	AllowIn  []string
}

// Egress maps the mode onto the internal egress vocabulary.
func (n Networking) Egress() string {
	switch n.Mode {
	case NetworkingAllowAll:
		return "nat"
	case NetworkingAllowlist:
		if len(n.AllowOut) > 0 {
			return "restricted"
		}
		return "none"
	default:
		return "none"
	}
}

// ModeFor derives the mode from internal host-translation fields (VM records / old image records only; not a user schema).
func ModeFor(egress string, allowOut, allowIn []string) string {
	if egress == "nat" {
		return NetworkingAllowAll
	}
	if len(allowOut) > 0 || len(allowIn) > 0 {
		return NetworkingAllowlist
	}
	return NetworkingDeny
}

// LegacyNetworkingError is the migration error for the removed
// pre-networking schema. One simple way only: networking:.
const LegacyNetworkingError = "legacy networking fields (firewall:/egress:/outbound:/inbound:) are removed; migrate to networking: {mode: deny|allowlist|allow-all, allow_out: [...], allow_in: [...]} and rebuild the image"

// LegacyNetworkingKeys reports whether a YAML map uses the removed
// firewall:/egress*/outbound*/inbound* networking fields.
func LegacyNetworkingKeys(m map[string]any) bool {
	for _, k := range []string{"firewall", "egress", "outbound",
		"egress_allow", "outbound_allow", "egress_deny", "outbound_deny",
		"inbound", "inbound_allow"} {
		if v, ok := m[k]; ok && v != nil && yamlx.Str(v) != "" {
			return true
		}
		if len(yamlx.Map(m[k])) > 0 || len(yamlx.StrList(m[k])) > 0 {
			return true
		}
	}
	return false
}

// ParseNetworkingBlock validates a networking: block. legacy is true
// when deprecated networking fields appear alongside it: that is a
// clear error, never a silent merge.
func ParseNetworkingBlock(nw map[string]any, legacy bool) (Networking, error) {
	if legacy {
		return Networking{}, fmt.Errorf("%s", LegacyNetworkingError)
	}
	n := Networking{
		Mode:     strings.ToLower(yamlx.Str(nw["mode"])),
		AllowOut: yamlx.StrList(nw["allow_out"]),
		AllowIn:  yamlx.StrList(nw["allow_in"]),
	}
	for k := range nw {
		switch k {
		case "mode", "allow_out", "allow_in":
		default:
			return Networking{}, fmt.Errorf("networking: unknown key %q (mode|allow_out|allow_in)", k)
		}
	}
	if n.Mode == "" {
		if len(n.AllowOut) > 0 || len(n.AllowIn) > 0 {
			n.Mode = NetworkingAllowlist
		} else {
			n.Mode = NetworkingDeny
		}
	}
	switch n.Mode {
	case NetworkingDeny:
		if len(n.AllowOut) > 0 || len(n.AllowIn) > 0 {
			return Networking{}, fmt.Errorf("networking: mode deny with allow_out/allow_in is contradictory; use mode: allowlist")
		}
	case NetworkingAllowlist:
		if len(n.AllowOut) == 0 && len(n.AllowIn) == 0 {
			return Networking{}, fmt.Errorf("networking: mode allowlist requires at least one allow_out or allow_in entry (or use mode: deny)")
		}
	case NetworkingAllowAll:
		if len(n.AllowOut) > 0 {
			return Networking{}, fmt.Errorf("networking: mode allow-all already opens all outbound; remove allow_out or use mode: allowlist")
		}
	default:
		return Networking{}, fmt.Errorf("networking: invalid mode %q (deny|allowlist|allow-all)", n.Mode)
	}
	if _, err := ValidateAllowEntries(append(append([]string{}, n.AllowOut...), n.AllowIn...)); err != nil {
		return Networking{}, fmt.Errorf("networking: %v", err)
	}
	return n, nil
}

// NetworkingSummary is the build/run one-liner: mode first, lists after.
func NetworkingSummary(mode string, allowOut, allowIn []string) string {
	if mode == "" {
		mode = ModeFor("", allowOut, allowIn)
	}
	switch mode {
	case NetworkingAllowAll:
		s := "networking: allow-all (outbound OPEN, explicit user decision; inbound deny except published ports"
		if len(allowIn) > 0 {
			s += " and allow_in: " + strings.Join(allowIn, ", ")
		}
		return s + "; metadata/LAN/loopback still blocked)"
	case NetworkingAllowlist:
		return fmt.Sprintf("networking: allowlist (allow_out: %s; allow_in: %s; everything else deny, incl. DNS/apt/apk/pip)",
			joinOrNone(allowOut), joinOrNone(allowIn))
	default:
		return "networking: deny (in: deny, out: deny — no access incl. apt/apk/pip/npm/DNS until networking allow_out is baked)"
	}
}

func joinOrNone(v []string) string {
	if len(v) == 0 {
		return "none"
	}
	return strings.Join(v, ", ")
}
