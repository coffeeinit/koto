package vm

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/capacity"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// --- Per-VM jailer UID/GID allocation ---
//
// Every jailed VM used to share uid/gid 1000: one escaped
// Firecracker process could read another VM's chroot files owned by
// the same uid. New VMs now get a unique uid (= gid) from a high
// range, stored in the record's jailer spec, so restarts reuse it
// and `rm` frees it implicitly (allocation scans live records).
// Existing records keep whatever uid they were created with.

const (
	// JailerUIDBase/JailerUIDCount bound the allocation range.
	// 100000+ avoids colliding with real host users; 65536 slots
	// is far past the 1000-VM host ceiling.
	JailerUIDBase  = 100000
	JailerUIDCount = 65536
)

// NextJailerUID returns the lowest uid in range not in used.
func NextJailerUID(used []int) (int, error) {
	taken := make(map[int]bool, len(used))
	for _, u := range used {
		taken[u] = true
	}
	for uid := JailerUIDBase; uid < JailerUIDBase+JailerUIDCount; uid++ {
		if !taken[uid] {
			return uid, nil
		}
	}
	return 0, fmt.Errorf("no free jailer uid in %d..%d", JailerUIDBase, JailerUIDBase+JailerUIDCount-1)
}

// allocateJailerUID picks a uid unused by any existing VM record.
// Callers hold the IP-allocation lock, which serialises VM creation
// across processes, so two concurrent creates cannot pick the same.
func allocateJailerUID() (int, error) {
	var used []int
	for _, v := range List() {
		if v.Jailer != nil && v.Jailer.UID > 0 {
			used = append(used, v.Jailer.UID)
		}
	}
	return NextJailerUID(used)
}

// --- Capacity admission ---

// CapacityReport is the host capacity snapshot over current records.
func CapacityReport() capacity.Report {
	usages := make([]capacity.Usage, 0)
	for _, v := range List() {
		usages = append(usages, capacity.Usage{
			Name: v.Name, CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, State: v.State,
		})
	}
	return capacity.NewReport(
		capacity.ProbeHost(state.Home()),
		capacity.SumAllocated(usages),
		capacity.LimitsFromEnv(),
	)
}

// --- Replicas ---

// ReplicaName names replica i (1-based) of a base: agent-001.
// Width grows past 999 (agent-1000) instead of truncating.
func ReplicaName(base string, i int) string {
	return fmt.Sprintf("%s-%03d", base, i)
}

// ReplicaNames returns the desired replica VM names for base x n.
// n <= 1 keeps the bare base name (existing single-VM behaviour).
func ReplicaNames(base string, n int) []string {
	if n <= 1 {
		return []string{base}
	}
	names := make([]string, n)
	for i := 1; i <= n; i++ {
		names[i-1] = ReplicaName(base, i)
	}
	return names
}

// ReplicaDelta splits desired replica names against existing VM
// names (same base) into create (desired, absent) and remove
// (existing replica names beyond the desired set). The bare base
// name is never in remove: scaling N -> 1 keeps agent and drops
// every numbered replica (agent-001..), because the desired set
// for 1 is the bare name alone; a hand-created VM that merely
// shares the prefix but is not a numbered replica is untouched.
func ReplicaDelta(base string, desired int, existing []string) (create, remove []string) {
	want := map[string]bool{}
	for _, n := range ReplicaNames(base, desired) {
		want[n] = true
	}
	have := map[string]bool{}
	for _, n := range existing {
		have[n] = true
	}
	for _, n := range ReplicaNames(base, desired) {
		if !have[n] {
			create = append(create, n)
		}
	}
	for _, n := range existing {
		if want[n] || n == base {
			continue
		}
		if idx, ok := ReplicaIndex(base, n); ok && (desired <= 1 || idx > desired) {
			remove = append(remove, n)
		}
	}
	return create, remove
}

// ReplicaIndex parses agent-007 -> 7 for base agent.
func ReplicaIndex(base, name string) (int, bool) {
	rest, ok := strings.CutPrefix(name, base+"-")
	if !ok || rest == "" {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 1 || ReplicaName(base, n) != name {
		return 0, false
	}
	return n, true
}

// --- Env/secret redaction for inspect ---

var secretKeyParts = []string{
	"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "AUTH",
	"CREDENTIAL", "PRIVATE", "SESSION", "COOKIE",
}

// IsSecretEnvKey reports whether an env var name looks secret-bearing.
func IsSecretEnvKey(key string) bool {
	up := strings.ToUpper(key)
	for _, p := range secretKeyParts {
		if strings.Contains(up, p) {
			return true
		}
	}
	return false
}

// RedactEnv masks values of secret-looking env entries: K=***.
// Non-secret entries pass through unchanged.
func RedactEnv(env []string) []string {
	out := make([]string, len(env))
	for i, e := range env {
		k, _, ok := strings.Cut(e, "=")
		if ok && IsSecretEnvKey(k) {
			out[i] = k + "=***"
		} else {
			out[i] = e
		}
	}
	return out
}

// RedactedCopy returns a copy of the VM record with secret env
// values masked, for inspect output. The stored record is untouched.
func (v *KotoVM) RedactedCopy() *KotoVM {
	cp := *v
	cp.Env = RedactEnv(v.Env)
	return &cp
}

// runReplicas expands `koto run/create --replicas N --name base`
// into N single-VM invocations named base-001..base-NNN, each
// inheriting the image firewall/profile/TTL through the normal
// single-VM path. Existing replicas are skipped (idempotent
// re-run), so scaling up is just re-running with a larger N;
// scale-down is apply/compose or `koto rm` of the delta (see
// ReplicaDelta). Published host ports are rejected: every replica
// would bind the same port.
func runReplicas(rest []string, imageArg, base string, n int, hasPorts, start bool, c Cmds) error {
	if base == "" {
		return errs.Fail(errs.ExitUsage, "--replicas needs --name BASE (replicas are named BASE-001..BASE-%03d)", n)
	}
	if hasPorts {
		return errs.Fail(errs.ExitUsage, "--replicas > 1 cannot publish host ports (every replica would bind the same port); remove -p or set --replicas 1")
	}
	if err := util.ValidName("vm", ReplicaName(base, n)); err != nil {
		return err
	}
	// Split rest into flag region + positional tail. Flags stop at
	// the image argument (StopAtPositional), so the first token
	// equal to imageArg starts the tail; flag values equal to the
	// image name before it would confuse this, so verify the
	// filtered region really dropped --replicas.
	imgIdx := len(rest)
	for i, tok := range rest {
		if tok == imageArg {
			imgIdx = i
			break
		}
	}
	var flags []string
	for i := 0; i < imgIdx; i++ {
		tok := rest[i]
		switch {
		case tok == "--replicas" || tok == "--name":
			i++ // skip value
		case strings.HasPrefix(tok, "--replicas=") || strings.HasPrefix(tok, "--name="):
		default:
			flags = append(flags, tok)
		}
	}
	for _, tok := range flags {
		if tok == "--replicas" || strings.HasPrefix(tok, "--replicas=") {
			return errs.Fail(errs.ExitUsage, "--replicas must come before the image argument")
		}
	}
	tail := rest[imgIdx:]
	for i := 1; i <= n; i++ {
		name := ReplicaName(base, i)
		if util.FileExists(JSONPath(name)) {
			util.Outf("%s  exists", name)
			continue
		}
		args := append([]string{}, flags...)
		args = append(args, "--name", name,
			"--label", "koto.replica.group="+base,
			"--label", fmt.Sprintf("koto.replica.index=%d", i))
		args = append(args, tail...)
		if err := RunCmd(args, start, c); err != nil {
			return errs.Fail(errs.ExitFailed, "replica %s (%d/%d): %v", name, i, n, err)
		}
	}
	return nil
}
