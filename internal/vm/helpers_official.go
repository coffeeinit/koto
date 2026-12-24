package vm

import (
	"fmt"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

const (
	JailerUIDBase  = 100000
	JailerUIDCount = 65536
)

var secretKeyParts = []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "AUTH", "CREDENTIAL", "PRIVATE", "SESSION", "COOKIE"}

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

// runReplicas expands --replicas N --name base into N single-VM
// run/create invocations named base-001..base-NNN through the normal
// path (each gets its own IP/firewall/jailer uid). Existing replicas
// are skipped, so scaling up is re-running with a larger N.
// Published host ports are rejected: replicas would bind one port.
func runReplicas(rest []string, imageArg, base string, n int, hasPorts, start bool, c Cmds) error {
	if hasPorts {
		return errs.Fail(errs.ExitUsage, "--replicas > 1 cannot publish host ports (-p); remove -p or use --replicas 1")
	}
	if base == "" {
		return errs.Fail(errs.ExitUsage, "--replicas needs --name BASE (replicas are BASE-001..BASE-%03d)", n)
	}
	var clean []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "--replicas" || a == "--name":
			i++ // skip value
		case strings.HasPrefix(a, "--replicas=") || strings.HasPrefix(a, "--name="):
		default:
			clean = append(clean, a)
		}
	}
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("%s-%03d", base, i)
		if _, err := Load(name); err == nil {
			continue // idempotent scale-up
		}
		args := append([]string{"--name", name}, clean...)
		if err := RunCmd(args, start, c); err != nil {
			return err
		}
	}
	return nil
}
