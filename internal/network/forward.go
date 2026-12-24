package network

// Docker coexistence: Docker sets iptables FORWARD policy DROP and
// jumps DOCKER-USER/DOCKER-FORWARD. koto's nft forward chain runs at
// priority -1 (before iptables filter priority 0), so a koto accept
// does NOT bypass a later iptables DROP — allowed guest egress timed
// out on a Docker host (Jana KVM proof 2026-12-22) while published
// ports (DNAT + hairpin) worked. Fix: scoped ACCEPT rules for the
// koto bridge+subnet in DOCKER-USER (Docker's documented user chain,
// evaluated before DOCKER-FORWARD), or FORWARD itself when Docker is
// absent. This does not widen policy: koto nft (priority -1) still
// drops first; only packets koto already accepted reach iptables.

import (
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// forwardRuleSpecs is the iptables rule bodies (no chain/op) accepting
// forwarded traffic out of and back into one koto bridge/subnet.
func forwardRuleSpecs(bridge, subnet string) [][]string {
	return [][]string{
		{"-i", bridge, "-s", subnet, "-m", "comment", "--comment", "koto-forward-" + bridge + "-out", "-j", "ACCEPT"},
		{"-o", bridge, "-d", subnet, "-m", "comment", "--comment", "koto-forward-" + bridge + "-in", "-j", "ACCEPT"},
	}
}

// forwardChain picks DOCKER-USER when Docker created it, else FORWARD.
func forwardChain() string {
	if _, err := util.RunToolOut("iptables", "-S", "DOCKER-USER"); err == nil {
		return "DOCKER-USER"
	}
	return "FORWARD"
}

// EnsureForwardAccept idempotently installs the bridge accept rules.
// No iptables binary = nft-only host, nothing to do (default policy
// accept there). Insert failure is loud: egress would silently break.
func EnsureForwardAccept(n *Network) error {
	if _, err := util.LookTool("iptables"); err != nil {
		return nil
	}
	chain := forwardChain()
	for _, spec := range forwardRuleSpecs(n.Bridge, n.Subnet) {
		if _, err := util.RunToolOut("iptables", append([]string{"-C", chain}, spec...)...); err == nil {
			continue // already present
		}
		if err := util.RunTool("iptables", append([]string{"-I", chain, "1"}, spec...)...); err != nil {
			return errs.Fail(errs.ExitHost,
				"iptables %s accept for bridge %s (%s) failed: %v — Docker FORWARD DROP would block allowed guest egress; add manually: iptables -I %s 1 -i %s -s %s -j ACCEPT",
				chain, n.Bridge, n.Subnet, err, chain, n.Bridge, n.Subnet)
		}
	}
	return nil
}

// RemoveForwardAccept deletes the bridge accept rules from both
// possible chains (Docker may have appeared/disappeared since setup).
// Best-effort, cleanup-safe: missing chain/rule is fine.
func RemoveForwardAccept(n *Network) {
	if _, err := util.LookTool("iptables"); err != nil {
		return
	}
	for _, chain := range []string{"DOCKER-USER", "FORWARD"} {
		for _, spec := range forwardRuleSpecs(n.Bridge, n.Subnet) {
			for i := 0; i < 4; i++ { // duplicates from older buggy runs
				if err := util.RunTool("iptables", append([]string{"-D", chain}, spec...)...); err != nil {
					break
				}
			}
		}
	}
}

// ForwardAcceptStatus reports (FORWARD policy is DROP, a koto accept
// rule exists) for doctor. No iptables = (false, false).
func ForwardAcceptStatus() (policyDrop, hasRule bool) {
	out, err := util.RunToolOut("iptables", "-S", "FORWARD")
	if err != nil {
		return false, false
	}
	policyDrop = strings.Contains(out, "-P FORWARD DROP")
	if strings.Contains(out, "koto-forward-") {
		hasRule = true
	}
	if du, err := util.RunToolOut("iptables", "-S", "DOCKER-USER"); err == nil &&
		strings.Contains(du, "koto-forward-") {
		hasRule = true
	}
	return policyDrop, hasRule
}
