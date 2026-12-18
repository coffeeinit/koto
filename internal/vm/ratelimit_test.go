package vm

import (
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/fc"
)

func buildDriveRL(args ...string) (*fc.RateLimiter, error) {
	fs := cli.NewFlags()
	f := registerDriveRateLimitFlags(fs)
	if _, err := fs.Parse(args, usageDriveRateLimitSet); err != nil {
		return nil, err
	}
	return f.build()
}

func TestDriveRateLimitFlagsFullBuckets(t *testing.T) {
	rl, err := buildDriveRL(
		"--bw-size", "10M", "--bw-refill", "500",
		"--one-time-burst", "1M",
		"--ops-size", "1000", "--ops-refill", "100")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if rl.Bandwidth.Size != 10<<20 || rl.Bandwidth.RefillTime != 500 || rl.Bandwidth.OneTimeBurst != 1<<20 {
		t.Fatalf("bandwidth bucket: %+v", rl.Bandwidth)
	}
	if rl.Ops.Size != 1000 || rl.Ops.RefillTime != 100 || rl.Ops.OneTimeBurst != 0 {
		t.Fatalf("ops bucket: %+v", rl.Ops)
	}
}

func TestDriveRateLimitFlagsDefaultsAndLegacy(t *testing.T) {
	// Legacy --bw-bytes: refill defaults to 1000ms (bytes per second).
	rl, err := buildDriveRL("--bw-bytes", "5M")
	if err != nil || rl.Bandwidth.Size != 5<<20 || rl.Bandwidth.RefillTime != 1000 || rl.Ops != nil {
		t.Fatalf("legacy: %+v err=%v", rl, err)
	}
	// Ops-only bucket, burst lands on ops.
	rl, err = buildDriveRL("--ops-size", "200", "--one-time-burst", "50")
	if err != nil || rl.Bandwidth != nil || rl.Ops.OneTimeBurst != 50 || rl.Ops.RefillTime != 1000 {
		t.Fatalf("ops-only: %+v err=%v", rl, err)
	}
}

func TestDriveRateLimitFlagsRejects(t *testing.T) {
	for _, args := range [][]string{
		{},                                           // no bucket
		{"--bw-refill", "500"},                       // refill without size
		{"--ops-refill", "500"},                      // refill without size
		{"--one-time-burst", "1M"},                   // burst without bucket
		{"--bw-size", "0"},                           // zero size
		{"--bw-size", "lots"},                        // bad size
		{"--bw-size", "1M", "--bw-refill", "0"},      // zero refill
		{"--bw-size", "1M", "--bw-refill", "-5"},     // negative refill
		{"--ops-size", "0"},                          // zero ops
		{"--ops-size", "1k"},                         // ops is a plain count
		{"--bw-bytes", "1M", "--bw-size", "2M"},      // alias conflict
		{"--bw-size", "1M", "--one-time-burst", "0"}, // zero burst
	} {
		if _, err := buildDriveRL(args...); err == nil {
			t.Fatalf("build %v: expected error", args)
		}
	}
}

func TestNetRateLimitFlags(t *testing.T) {
	fs := cli.NewFlags()
	f := registerNetRateLimitFlags(fs)
	if _, err := fs.Parse([]string{
		"--rx-bw", "10M", "--rx-refill", "250", "--rx-burst", "2M",
		"--tx-ops", "5000",
	}, usageNetRateLimitSet); err != nil {
		t.Fatal(err)
	}
	rx, tx, err := f.build()
	if err != nil {
		t.Fatal(err)
	}
	if rx.Bandwidth.Size != 10<<20 || rx.Bandwidth.RefillTime != 250 || rx.Bandwidth.OneTimeBurst != 2<<20 {
		t.Fatalf("rx bucket: %+v", rx.Bandwidth)
	}
	if tx.Bandwidth != nil || tx.Ops.Size != 5000 || tx.Ops.RefillTime != 1000 {
		t.Fatalf("tx bucket: %+v", tx)
	}
	// No direction at all, and refill-only, are errors.
	fs = cli.NewFlags()
	f = registerNetRateLimitFlags(fs)
	_, _ = fs.Parse(nil, usageNetRateLimitSet)
	if _, _, err := f.build(); err == nil || !strings.Contains(err.Error(), "at least one direction") {
		t.Fatalf("empty net rate limit: %v", err)
	}
	fs = cli.NewFlags()
	f = registerNetRateLimitFlags(fs)
	_, _ = fs.Parse([]string{"--rx-refill", "100"}, usageNetRateLimitSet)
	if _, _, err := f.build(); err == nil {
		t.Fatal("rx-refill without rx-bw must fail")
	}
}

// Rate limits persist on the record of a stopped VM and clear on rm, without
// needing a live Firecracker API socket.
func TestApplyRateLimitsPersistOnStoppedVM(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	v := &KotoVM{
		Name: "web", State: "created",
		Mounts: []VMMount{{DriveID: "data", Volume: "data-vol", Dest: "/data"}},
		Pmem:   []VMPmemConfig{{ID: "pm0", PathOnHost: "/tmp/pm0"}},
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	rl, err := buildDriveRL("--bw-size", "10M", "--ops-size", "100")
	if err != nil {
		t.Fatal(err)
	}
	if err := applyDriveRateLimit(v, "data", rl); err != nil {
		t.Fatalf("drive set: %v", err)
	}
	if err := applyPmemRateLimit(v, "pm0", rl); err != nil {
		t.Fatalf("pmem set: %v", err)
	}
	fs := cli.NewFlags()
	nf := registerNetRateLimitFlags(fs)
	_, _ = fs.Parse([]string{"--rx-bw", "1M"}, usageNetRateLimitSet)
	rx, tx, err := nf.build()
	if err != nil {
		t.Fatal(err)
	}
	if err := applyNetRateLimit(v, "eth0", rx, tx, false); err != nil {
		t.Fatalf("net set: %v", err)
	}
	got, err := Load("web")
	if err != nil {
		t.Fatal(err)
	}
	if got.Mounts[0].RateLimiter == nil || got.Mounts[0].RateLimiter.Ops.Size != 100 {
		t.Fatalf("drive limiter not persisted: %+v", got.Mounts[0].RateLimiter)
	}
	if got.Pmem[0].RateLimiter == nil || got.Pmem[0].RateLimiter.Bandwidth.Size != 10<<20 {
		t.Fatalf("pmem limiter not persisted: %+v", got.Pmem[0].RateLimiter)
	}
	if got.RxRateLimiter == nil || got.TxRateLimiter != nil {
		t.Fatalf("net limiters: rx=%+v tx=%+v", got.RxRateLimiter, got.TxRateLimiter)
	}
	// Unknown drive/pmem/iface on a stopped VM are errors, not silent no-ops.
	if err := applyDriveRateLimit(got, "nope", rl); err == nil {
		t.Fatal("unknown drive must fail")
	}
	if err := applyPmemRateLimit(got, "nope", rl); err == nil {
		t.Fatal("unknown pmem must fail")
	}
	if err := applyNetRateLimit(got, "eth1", rx, nil, false); err == nil {
		t.Fatal("unknown iface must fail")
	}
	// rm clears the record.
	if err := applyDriveRateLimit(got, "data", nil); err != nil {
		t.Fatal(err)
	}
	if err := applyNetRateLimit(got, "eth0", nil, nil, true); err != nil {
		t.Fatal(err)
	}
	got, _ = Load("web")
	if got.Mounts[0].RateLimiter != nil || got.RxRateLimiter != nil {
		t.Fatalf("rm did not clear: mount=%+v rx=%+v", got.Mounts[0].RateLimiter, got.RxRateLimiter)
	}
}
