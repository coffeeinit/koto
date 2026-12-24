package vm

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
)

func fwSetup(t *testing.T) {
	t.Helper()
	t.Setenv("KOTO_HOME", t.TempDir())
	oldOp := firewallOperator
	firewallOperator = func() string { return "operator-test" }
	t.Cleanup(func() { firewallOperator = oldOp })
	if err := network.Save(&network.Network{
		Name: "default", Driver: "nat", Subnet: "172.24.0.0/24",
		Gateway: "172.24.0.1", Mode: "bridge", Bridge: "kotobr0",
		Outbound: "none", InboundDefault: "deny",
	}); err != nil {
		t.Fatal(err)
	}
}

func fwVM(t *testing.T, name, egress string, out, in []string) *KotoVM {
	t.Helper()
	v := &KotoVM{
		Name: name, Hostname: name, Image: "agent:latest", State: "created",
		Network: "default", IP: "172.24.0.2", Restart: "no",
		Egress: egress, EgressAllow: out, InboundAllow: in,
		CreatedAt: "2026-12-22T00:00:00Z",
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	return v
}

func fwCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return captureStdout(t, func() error {
		return network.Group(append([]string{"firewall"}, args...), NetworkHooks())
	})
}

func fwMust(t *testing.T, args ...string) string {
	t.Helper()
	out, err := fwCmd(t, args...)
	if err != nil {
		t.Fatalf("network firewall %v: %v (out %q)", args, err, out)
	}
	return out
}

func TestFirewallOverrideAddRemoveModeResetAudit(t *testing.T) {
	fwSetup(t)
	fwVM(t, "agent", "restricted", []string{"pypi.org:443"}, []string{"10.0.0.0/8:8080"})

	// Baseline captured at create; effective == baked, no override.
	v, err := Load("agent")
	if err != nil {
		t.Fatal(err)
	}
	if v.BakedFirewallMode != "allowlist" || v.FirewallOverride != nil ||
		v.EffectiveFirewall().AllowOut[0] != "pypi.org:443" {
		t.Fatalf("baseline wrong: %+v eff %+v", v, v.EffectiveFirewall())
	}

	// add allow_out + allow_in
	out := fwMust(t, "allow", "add", "agent", "crates.io:443", "--json")
	var view struct {
		VM string `json:"vm"`
		NetworkingView
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatalf("add --json: %v\n%s", err, out)
	}
	if view.HostOverride == nil || view.HostOverride.Version != 1 ||
		view.HostOverride.UpdatedBy != "operator-test" || view.HostOverride.UpdatedAt == "" ||
		len(view.Effective.AllowOut) != 2 || view.Baked.AllowOut[0] != "pypi.org:443" {
		t.Fatalf("add view wrong: %+v", view)
	}
	fwMust(t, "allow", "add", "agent", "192.168.1.0/24:9090", "--in")
	// duplicate add is a no-op (no version bump)
	fwMust(t, "allow", "add", "agent", "crates.io:443")
	v, _ = Load("agent")
	if v.FirewallOverride.Version != 2 || len(v.FirewallOverride.AllowIn) != 2 {
		t.Fatalf("after adds: %+v", v.FirewallOverride)
	}
	// invalid entry rejected, nothing changes
	if _, err := fwCmd(t, "allow", "add", "agent", "not a host!!"); err == nil {
		t.Fatal("invalid entry must be rejected")
	}
	// remove
	fwMust(t, "allow", "remove", "agent", "pypi.org:443")
	if _, err := fwCmd(t, "allow", "remove", "agent", "pypi.org:443"); err == nil {
		t.Fatal("removing a missing entry must error")
	}
	v, _ = Load("agent")
	if got := v.EffectiveFirewall().AllowOut; len(got) != 1 || got[0] != "crates.io:443" {
		t.Fatalf("effective after remove: %v", got)
	}
	// Baked fields never mutated by the override.
	if v.EgressAllow[0] != "pypi.org:443" || v.BakedFirewallAllowOut[0] != "pypi.org:443" {
		t.Fatalf("baseline mutated: egress %v baked %v", v.EgressAllow, v.BakedFirewallAllowOut)
	}

	// mode deny: effective empty, stored lists kept.
	fwMust(t, "mode", "agent", "deny")
	v, _ = Load("agent")
	if eff := v.EffectiveFirewall(); eff.Mode != "deny" || len(eff.AllowOut) != 0 || len(eff.AllowIn) != 0 {
		t.Fatalf("deny effective: %+v", eff)
	}
	if len(v.FirewallOverride.AllowOut) != 1 {
		t.Fatalf("deny must keep stored lists: %+v", v.FirewallOverride)
	}
	// back to allowlist restores stored lists.
	fwMust(t, "mode", "agent", "allowlist")
	v, _ = Load("agent")
	if eff := v.EffectiveFirewall(); eff.Mode != "allowlist" || len(eff.AllowOut) != 1 {
		t.Fatalf("allowlist effective: %+v", eff)
	}

	// allow-all needs the explicit flag.
	if _, err := fwCmd(t, "mode", "agent", "allow-all"); err == nil ||
		!strings.Contains(err.Error(), "--allow-all") {
		t.Fatalf("allow-all without flag must be rejected, got %v", err)
	}
	stderr, err := captureStderr(t, func() error {
		_, err := fwCmd(t, "mode", "agent", "allow-all", "--allow-all")
		return err
	})
	if err != nil || !strings.Contains(stderr, "WARNING") || !strings.Contains(stderr, "allow-all") {
		t.Fatalf("allow-all with flag: err %v stderr %q", err, stderr)
	}
	v, _ = Load("agent")
	if eff := v.EffectiveFirewall(); eff.Mode != "allow-all" || len(eff.AllowOut) != 0 || len(eff.AllowIn) != 2 {
		t.Fatalf("allow-all effective: %+v", eff)
	}

	// reset restores the original baked baseline exactly.
	fwMust(t, "reset", "agent")
	v, _ = Load("agent")
	if v.FirewallOverride != nil {
		t.Fatalf("reset must clear override: %+v", v.FirewallOverride)
	}
	if eff := v.EffectiveFirewall(); eff.Mode != "allowlist" ||
		len(eff.AllowOut) != 1 || eff.AllowOut[0] != "pypi.org:443" ||
		len(eff.AllowIn) != 1 || eff.AllowIn[0] != "10.0.0.0/8:8080" {
		t.Fatalf("reset effective != baked: %+v", eff)
	}

	// Audit: one JSON line per actual change, 0600, decision=change
	// via network audit --json. Changes: add, add-in, remove, deny,
	// allowlist, allow-all, reset = 7 (duplicate/invalid/rejected
	// attempts are not changes).
	st, err := os.Stat(network.FirewallAuditLogPath())
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("audit.log perms: %v %v", st, err)
	}
	if st, err := os.Stat(JSONPath("agent")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("vm.json perms: %v %v", st, err)
	}
	out, err = captureStdout(t, func() error {
		return network.AuditCmd([]string{"--json", "--vm", "agent", "--limit", "50"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var entries []network.AuditEntry
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatalf("audit --json: %v\n%s", err, out)
	}
	if len(entries) != 7 {
		t.Fatalf("audit entries = %d, want 7: %+v", len(entries), entries)
	}
	for _, e := range entries {
		if e.Decision != "change" || e.Kind != "firewall" || e.Who != "operator-test" ||
			e.Old == nil || e.New == nil || e.Time == "" {
			t.Fatalf("bad audit entry: %+v", e)
		}
	}
	if entries[0].Action != "allow-add" || entries[6].Action != "reset" ||
		entries[6].New.Mode != "allowlist" {
		t.Fatalf("audit sequence wrong: %+v ... %+v", entries[0], entries[6])
	}
}

func TestFirewallOverrideDenyAddSwitchesAllowlistAndList(t *testing.T) {
	fwSetup(t)
	fwVM(t, "locked", "none", nil, nil)
	fwMust(t, "allow", "add", "locked", "pypi.org:443")
	v, _ := Load("locked")
	if eff := v.EffectiveFirewall(); eff.Mode != "allowlist" || len(eff.AllowOut) != 1 {
		t.Fatalf("deny+add must switch to allowlist: %+v", eff)
	}
	if v.BakedFirewall().Mode != "deny" {
		t.Fatalf("baked must stay deny: %+v", v.BakedFirewall())
	}
	out := fwMust(t, "allow", "list", "locked", "--json")
	if !strings.Contains(out, `"host_override"`) || !strings.Contains(out, `"effective"`) {
		t.Fatalf("list --json shape: %s", out)
	}
	// Short alias: koto network allow list VM
	out, err := captureStdout(t, func() error {
		return network.Group([]string{"allow", "list", "locked"}, NetworkHooks())
	})
	if err != nil || !strings.Contains(out, "effective") {
		t.Fatalf("alias allow list: %v %q", err, out)
	}
	// Old network-rules form still works (disambiguation).
	out, err = captureStdout(t, func() error {
		return network.Group([]string{"firewall", "ls", "default"}, NetworkHooks())
	})
	if err != nil {
		t.Fatalf("old firewall ls NETWORK broken: %v %q", err, out)
	}
}

func TestFirewallOverrideGuestEditZeroEffect(t *testing.T) {
	fwSetup(t)
	dir := t.TempDir()
	yml := filepath.Join(dir, "koto.yml")
	fcYml := filepath.Join(dir, "firecracker.yml")
	buildYml := filepath.Join(dir, "firecracker-build.yml")
	deny := "networking:\n  firewall:\n    mode: deny\n"
	if err := os.WriteFile(yml, []byte(deny), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fcYml, []byte(deny), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(buildYml, []byte(deny), 0o644); err != nil {
		t.Fatal(err)
	}
	fwVM(t, "agent", "none", nil, nil)
	// Guest/AI (or anyone) edits the files after create to open
	// everything: zero effect, start reads the record only.
	open := "networking:\n  firewall:\n    mode: allow-all\n    allow_out: [\"crates.io:443\"]\n"
	for _, p := range []string{yml, fcYml, buildYml} {
		if err := os.WriteFile(p, []byte(open), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	v, err := Load("agent")
	if err != nil {
		t.Fatal(err)
	}
	if eff := v.EffectiveFirewall(); eff.Mode != "deny" || len(eff.AllowOut) != 0 {
		t.Fatalf("file edit changed effective policy: %+v", eff)
	}
	n, _ := network.Load("default")
	pol := VMFirewallPolicyFor(v, n)
	if pol.Outbound != "none" || len(pol.AllowOut) != 0 {
		t.Fatalf("file edit reached nft policy: %+v", pol)
	}
}

func TestFirewallOverrideNFTAndDNSReflectEffective(t *testing.T) {
	fwSetup(t)
	fwVM(t, "agent", "restricted", []string{"pypi.org:443"}, nil)
	fwMust(t, "allow", "add", "agent", "203.0.113.0/24:8443")
	fwMust(t, "allow", "add", "agent", "10.0.0.0/8:8080", "--in")
	v, _ := Load("agent")
	n, _ := network.Load("default")
	pol := VMFirewallPolicyFor(v, n)
	script, err := network.BuildVMFirewallScript(pol)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "203.0.113.0/24 tcp dport 8443 accept") ||
		!strings.Contains(script, "ip saddr 10.0.0.0/8 ip daddr 172.24.0.2 tcp dport 8080 accept") {
		t.Fatalf("nft script does not reflect override:\n%s", script)
	}
	// DNS decision uses the override config ApplyVMFirewall writes.
	cfg := network.VMFirewallConfig{VMName: "agent", GuestIP: v.IP, AllowOut: pol.AllowOut, Outbound: pol.Outbound}
	if _, ok := network.DNSDecision(v.IP, "pypi.org", []network.VMFirewallConfig{cfg}); !ok {
		t.Fatal("DNS must allow baked+override domain pypi.org")
	}
	if _, ok := network.DNSDecision(v.IP, "evil.example.com", []network.VMFirewallConfig{cfg}); ok {
		t.Fatal("DNS must deny non-allowlisted domain")
	}
	// Removing the domain from the override denies it in DNS too.
	fwMust(t, "allow", "remove", "agent", "pypi.org:443")
	v, _ = Load("agent")
	pol = VMFirewallPolicyFor(v, n)
	cfg.AllowOut = pol.AllowOut
	if _, ok := network.DNSDecision(v.IP, "pypi.org", []network.VMFirewallConfig{cfg}); ok {
		t.Fatal("DNS must deny pypi.org after override removal")
	}
	// Mode deny: nft has no allow rules, DNS config empty.
	fwMust(t, "mode", "agent", "deny")
	v, _ = Load("agent")
	pol = VMFirewallPolicyFor(v, n)
	script, err = network.BuildVMFirewallScript(pol)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(script, "koto-fw-allow-out") || strings.Contains(script, "koto-fw-allow-in") ||
		len(pol.AllowOut) != 0 {
		t.Fatalf("deny nft must have no allows:\n%s", script)
	}
}

func TestFirewallOverrideLiveApplyAndRollback(t *testing.T) {
	fwSetup(t)
	v := fwVM(t, "agent", "restricted", []string{"pypi.org:443"}, nil)
	// Fake a live supervisor process so Load keeps state=running.
	proc := exec.Command("bash", "-c", `exec -a "koto supervisor agent" sleep 30`)
	if err := proc.Start(); err != nil {
		t.Skipf("cannot spawn fake supervisor: %v", err)
	}
	defer func() { _ = proc.Process.Kill(); _ = proc.Wait() }()
	for deadline := time.Now().Add(2 * time.Second); !util.PidMatches(proc.Process.Pid, "supervisor", "agent"); {
		if time.Now().After(deadline) {
			t.Skip("fake supervisor identity never appeared")
		}
		time.Sleep(10 * time.Millisecond)
	}
	v.State, v.PID = "running", proc.Process.Pid
	if err := Save(v); err != nil {
		t.Fatal(err)
	}

	oldApply := applyVMFirewall
	defer func() { applyVMFirewall = oldApply }()

	// Apply failure rolls the record back and writes no audit entry.
	applyVMFirewall = func(network.VMFirewallPolicy) error { return errors.New("nft boom") }
	if _, err := fwCmd(t, "allow", "add", "agent", "crates.io:443"); err == nil ||
		!strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("apply failure must roll back, got %v", err)
	}
	got, _ := Load("agent")
	if got.FirewallOverride != nil {
		t.Fatalf("rollback left override: %+v", got.FirewallOverride)
	}
	if _, err := os.Stat(network.FirewallAuditLogPath()); !os.IsNotExist(err) {
		t.Fatalf("rolled-back change must not audit, stat err %v", err)
	}

	// Successful live apply receives the effective policy.
	var applied *network.VMFirewallPolicy
	applyVMFirewall = func(p network.VMFirewallPolicy) error { applied = &p; return nil }
	fwMust(t, "allow", "add", "agent", "crates.io:443")
	if applied == nil || len(applied.AllowOut) != 2 || applied.Outbound != "restricted" {
		t.Fatalf("live apply policy wrong: %+v", applied)
	}
	got, _ = Load("agent")
	if got.FirewallOverride == nil || got.State != "running" {
		t.Fatalf("record after live add: %+v", got)
	}
}

func TestFirewallOverrideInspectAndPSJSON(t *testing.T) {
	fwSetup(t)
	fwVM(t, "agent", "restricted", []string{"pypi.org:443"}, nil)
	fwMust(t, "allow", "add", "agent", "crates.io:443")

	out, err := captureStdout(t, func() error { return InspectCmd([]string{"--json", "agent"}) })
	if err != nil {
		t.Fatal(err)
	}
	var objs []struct {
		Name       string         `json:"Name"`
		Networking NetworkingView `json:"networking"`
	}
	if err := json.Unmarshal([]byte(out), &objs); err != nil || len(objs) != 1 {
		t.Fatalf("inspect json: %v\n%s", err, out)
	}
	nw := objs[0].Networking
	if nw.Baked.Mode != "allowlist" || nw.HostOverride == nil ||
		len(nw.Effective.AllowOut) != 2 {
		t.Fatalf("inspect networking wrong: %+v", nw)
	}

	out, err = captureStdout(t, func() error { return PSCmd([]string{"-a", "--json"}) })
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name       string         `json:"Name"`
		Networking NetworkingView `json:"networking"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("ps json: %v\n%s", err, out)
	}
	if rows[0].Networking.HostOverride == nil ||
		rows[0].Networking.Effective.AllowOut[1] != "crates.io:443" {
		t.Fatalf("ps networking wrong: %+v", rows[0].Networking)
	}
}
