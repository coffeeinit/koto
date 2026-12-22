package vm

import (
	"strconv"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

// Token-bucket rate-limit flags (spec §27). Firecracker's RateLimiter has a
// bandwidth bucket and an ops bucket, each {size, one_time_burst,
// refill_time}: the bucket holds `size` tokens, refills over `refill_time`
// milliseconds, and `one_time_burst` is extra capacity usable once at start.
//
//	koto vm drive rate-limit set VM DRIVE-ID
//	    [--bw-size BYTES] [--bw-refill MS] [--one-time-burst BYTES]
//	    [--ops-size N] [--ops-refill MS]
//	koto vm pmem rate-limit set VM ID   (same flags)
//	koto vm network-interface rate-limit set VM IFACE-ID
//	    [--rx-bw BYTES] [--rx-refill MS] [--rx-burst BYTES]
//	    [--rx-ops N] [--rx-ops-refill MS]   (and --tx-* likewise)
//
// --bw-bytes is the pre-spec spelling of --bw-size and stays as an alias.
// Sizes accept size syntax (10M, 512k); refill defaults to 1000ms, so
// --bw-size 10M alone means 10MiB/s. --one-time-burst applies to the
// bandwidth bucket, or to the ops bucket when no bandwidth bucket is given.
const (
	usageDriveRateLimitSet = cli.UsageVmDriveRateLimitSet
	usagePmemRateLimitSet  = cli.UsageVmPmemRateLimitSet
	usageNetRateLimitSet   = cli.UsageVmNetworkInterfaceRateLimitSet
)

// bucketSpec is the raw flag values for one RateLimiter.
type bucketSpec struct {
	bwFlag, opsFlag             string // bucket flag names, for error messages
	bwRefillFlag, opsRefillFlag string
	bwSize                      string
	bwRefill                    int
	bwRefillSeen                bool
	burst                       string
	opsSize                     string
	opsRefill                   int
	opsRefillSeen               bool
}

// build validates the spec and returns the limiter, or (nil, nil) when no
// bucket was requested at all.
func (s bucketSpec) build() (*fc.RateLimiter, error) {
	var bw, ops *fc.TokenBucket
	if s.bwSize != "" {
		size, err := util.ParseSize(s.bwSize)
		if err != nil || size < 1 {
			return nil, errs.Fail(errs.ExitUsage, "invalid --%s %q (want a positive byte count, e.g. 10485760 or 10M)", s.bwFlag, s.bwSize)
		}
		refill, err := refillOrDefault("--"+s.bwRefillFlag, s.bwRefill, s.bwRefillSeen)
		if err != nil {
			return nil, err
		}
		bw = &fc.TokenBucket{Size: size, RefillTime: refill}
	} else if s.bwRefillSeen {
		return nil, errs.Fail(errs.ExitUsage, "--%s needs --%s (a refill time alone does not define a bucket)", s.bwRefillFlag, s.bwFlag)
	}
	if s.opsSize != "" {
		size, err := strconv.ParseInt(s.opsSize, 10, 64)
		if err != nil || size < 1 {
			return nil, errs.Fail(errs.ExitUsage, "invalid --%s %q (want a positive operation count)", s.opsFlag, s.opsSize)
		}
		refill, err := refillOrDefault("--"+s.opsRefillFlag, s.opsRefill, s.opsRefillSeen)
		if err != nil {
			return nil, err
		}
		ops = &fc.TokenBucket{Size: size, RefillTime: refill}
	} else if s.opsRefillSeen {
		return nil, errs.Fail(errs.ExitUsage, "--%s needs --%s (a refill time alone does not define a bucket)", s.opsRefillFlag, s.opsFlag)
	}
	if bw == nil && ops == nil {
		if s.burst != "" {
			return nil, errs.Fail(errs.ExitUsage, "a burst needs a bucket: give --%s or --%s as well", s.bwFlag, s.opsFlag)
		}
		return nil, nil
	}
	if s.burst != "" {
		burst, err := util.ParseSize(s.burst)
		if err != nil || burst < 1 {
			return nil, errs.Fail(errs.ExitUsage, "invalid burst %q (want a positive byte count, e.g. 1M)", s.burst)
		}
		if bw != nil {
			bw.OneTimeBurst = burst
		} else {
			ops.OneTimeBurst = burst
		}
	}
	return &fc.RateLimiter{Bandwidth: bw, Ops: ops}, nil
}

func refillOrDefault(flag string, refill int, seen bool) (int64, error) {
	if !seen {
		return 1000, nil
	}
	if refill < 1 {
		return 0, errs.Fail(errs.ExitUsage, "invalid %s %d (want a positive refill time in milliseconds)", flag, refill)
	}
	return int64(refill), nil
}

// zeroRateLimiter is the PATCH body that removes a rate limit: Firecracker
// treats a zero-size bucket as "no limit".
func zeroRateLimiter() *fc.RateLimiter {
	return &fc.RateLimiter{
		Bandwidth: &fc.TokenBucket{Size: 0, RefillTime: 0},
		Ops:       &fc.TokenBucket{Size: 0, RefillTime: 0},
	}
}

// driveRateLimitFlags registers the drive/pmem token-bucket flags on fs and
// returns a builder for the parsed values.
type driveRateLimitFlags struct {
	fs                     *cli.FlagSpec
	bwBytes, bwSize, burst string
	opsSize                string
	bwRefill, opsRefill    int
}

func registerDriveRateLimitFlags(fs *cli.FlagSpec) *driveRateLimitFlags {
	f := &driveRateLimitFlags{fs: fs}
	fs.Str("bw-bytes", &f.bwBytes) // legacy alias of --bw-size
	fs.Str("bw-size", &f.bwSize)
	fs.Int("bw-refill", &f.bwRefill)
	fs.Str("one-time-burst", &f.burst)
	fs.Str("ops-size", &f.opsSize)
	fs.Int("ops-refill", &f.opsRefill)
	return f
}

func (f *driveRateLimitFlags) build() (*fc.RateLimiter, error) {
	if f.bwBytes != "" && f.bwSize != "" {
		return nil, errs.Fail(errs.ExitUsage, "--bw-bytes and --bw-size are the same flag; give only one")
	}
	bwSize := f.bwSize
	if bwSize == "" {
		bwSize = f.bwBytes
	}
	rl, err := bucketSpec{
		bwFlag: "bw-size", opsFlag: "ops-size", bwRefillFlag: "bw-refill", opsRefillFlag: "ops-refill",
		bwSize: bwSize, bwRefill: f.bwRefill, bwRefillSeen: f.fs.Seen("bw-refill"),
		burst:   f.burst,
		opsSize: f.opsSize, opsRefill: f.opsRefill, opsRefillSeen: f.fs.Seen("ops-refill"),
	}.build()
	if err != nil {
		return nil, err
	}
	if rl == nil {
		return nil, errs.Fail(errs.ExitUsage,
			"give at least one bucket: --bw-size BYTES and/or --ops-size N (refill defaults to 1000ms)")
	}
	return rl, nil
}

// netRateLimitFlags registers the per-direction network token-bucket flags
// (--rx-bw/--tx-bw and their refill/burst/ops companions).
type netRateLimitFlags struct {
	fs     *cli.FlagSpec
	rx, tx netDirectionFlags
}

type netDirectionFlags struct {
	bw, burst, ops    string
	refill, opsRefill int
}

func registerNetRateLimitFlags(fs *cli.FlagSpec) *netRateLimitFlags {
	f := &netRateLimitFlags{fs: fs}
	for _, d := range []struct {
		prefix string
		dir    *netDirectionFlags
	}{{"rx", &f.rx}, {"tx", &f.tx}} {
		fs.Str(d.prefix+"-bw", &d.dir.bw)
		fs.Int(d.prefix+"-refill", &d.dir.refill)
		fs.Str(d.prefix+"-burst", &d.dir.burst)
		fs.Str(d.prefix+"-ops", &d.dir.ops)
		fs.Int(d.prefix+"-ops-refill", &d.dir.opsRefill)
	}
	return f
}

// seen reports whether any rx/tx limiter flag was given.
func (f *netRateLimitFlags) seen() bool {
	return f.fs.Seen("rx-bw,rx-refill,rx-burst,rx-ops,rx-ops-refill,tx-bw,tx-refill,tx-burst,tx-ops,tx-ops-refill")
}

// build returns the rx and tx limiters; a direction the user did not mention
// is nil, so PATCHing leaves it unchanged (spec §9). At least one direction
// is required.
func (f *netRateLimitFlags) build() (rx, tx *fc.RateLimiter, err error) {
	if rx, err = f.direction("rx", f.rx); err != nil {
		return nil, nil, err
	}
	if tx, err = f.direction("tx", f.tx); err != nil {
		return nil, nil, err
	}
	if rx == nil && tx == nil {
		return nil, nil, errs.Fail(errs.ExitUsage,
			"at least one direction is required: --rx-bw/--rx-ops and/or --tx-bw/--tx-ops")
	}
	return rx, tx, nil
}

func (f *netRateLimitFlags) direction(prefix string, d netDirectionFlags) (*fc.RateLimiter, error) {
	return bucketSpec{
		bwFlag: prefix + "-bw", opsFlag: prefix + "-ops", bwRefillFlag: prefix + "-refill", opsRefillFlag: prefix + "-ops-refill",
		bwSize: d.bw, bwRefill: d.refill, bwRefillSeen: f.fs.Seen(prefix + "-refill"),
		burst:   d.burst,
		opsSize: d.ops, opsRefill: d.opsRefill, opsRefillSeen: f.fs.Seen(prefix + "-ops-refill"),
	}.build()
}

// The apply* helpers persist a rate limiter on the VM record (so it is
// re-applied at boot and shown by inspect) and PATCH the live Firecracker
// API when the VM is running or paused, rolling the record back if the
// PATCH fails (recordBeforeAPI). A nil limiter removes the limit.

func applyDriveRateLimit(v *KotoVM, driveID string, rl *fc.RateLimiter) error {
	if err := fc.ValidateRateLimiter("drive "+driveID+" rate_limiter", rl); err != nil {
		return err
	}
	idx := -1
	patchID := driveID
	for i := range v.Mounts {
		if driveID == v.Mounts[i].DriveID || driveID == v.Mounts[i].Volume {
			idx = i
			if v.Mounts[i].DriveID != "" {
				patchID = v.Mounts[i].DriveID
			}
			break
		}
	}
	if idx < 0 && !isLive(v) {
		return errs.NotFound("drive", driveID)
	}
	var orig *KotoVM
	if idx >= 0 {
		var err error
		if orig, err = cloneVM(v); err != nil {
			return err
		}
		v.Mounts[idx].RateLimiter = rl
	}
	if orig != nil {
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
	}
	patch := rl
	if patch == nil {
		patch = zeroRateLimiter()
	}
	if err := recordBeforeAPI(v, orig, isLive(v), func() error {
		return fc.NewClient(APIPath(v.Name)).PatchDrive(fc.DrivePatch{
			DriveID: patchID, RateLimiter: patch,
		})
	}); err != nil {
		return err
	}
	if !isLive(v) {
		util.Outf("%s %s", v.Name, driveID)
	}
	return nil
}

func applyPmemRateLimit(v *KotoVM, id string, rl *fc.RateLimiter) error {
	if err := fc.ValidateRateLimiter("pmem "+id+" rate_limiter", rl); err != nil {
		return err
	}
	idx := -1
	for i := range v.Pmem {
		if v.Pmem[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 && !isLive(v) {
		return errs.NotFound("pmem", id)
	}
	var orig *KotoVM
	if idx >= 0 {
		var err error
		if orig, err = cloneVM(v); err != nil {
			return err
		}
		v.Pmem[idx].RateLimiter = rl
	}
	if orig != nil {
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
	}
	patch := rl
	if patch == nil {
		patch = zeroRateLimiter()
	}
	if err := recordBeforeAPI(v, orig, isLive(v), func() error {
		return fc.NewClient(APIPath(v.Name)).PatchPmem(fc.PmemPatch{
			ID: id, RateLimiter: patch,
		})
	}); err != nil {
		return err
	}
	if !isLive(v) {
		util.Outf("%s %s", v.Name, id)
	}
	return nil
}

// applyNetRateLimit sets the rx/tx limiters of eth0 or an extra
// interface. A nil direction means "leave unchanged" on set; on rm
// both directions are cleared.
func applyNetRateLimit(v *KotoVM, ifaceID string, rx, tx *fc.RateLimiter, remove bool) error {
	if err := fc.ValidateRateLimiter(ifaceID+" rx_rate_limiter", rx); err != nil {
		return err
	}
	if err := fc.ValidateRateLimiter(ifaceID+" tx_rate_limiter", tx); err != nil {
		return err
	}
	idx := -1
	if ifaceID != "eth0" {
		for i, e := range v.ExtraInterfaces {
			if e.ID == ifaceID {
				idx = i
				break
			}
		}
		if idx < 0 && !isLive(v) {
			return errs.NotFound("network interface", ifaceID)
		}
	}
	var orig *KotoVM
	if ifaceID == "eth0" || idx >= 0 {
		var err error
		if orig, err = cloneVM(v); err != nil {
			return err
		}
	}
	if ifaceID == "eth0" {
		if remove {
			v.RxRateLimiter, v.TxRateLimiter = nil, nil
		} else {
			if rx != nil {
				v.RxRateLimiter = rx
			}
			if tx != nil {
				v.TxRateLimiter = tx
			}
		}
	} else if idx >= 0 {
		if remove {
			v.ExtraInterfaces[idx].RxRateLimiter = nil
			v.ExtraInterfaces[idx].TxRateLimiter = nil
		} else {
			if rx != nil {
				v.ExtraInterfaces[idx].RxRateLimiter = rx
			}
			if tx != nil {
				v.ExtraInterfaces[idx].TxRateLimiter = tx
			}
		}
	}
	if orig != nil {
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
	}
	patch := fc.NetworkInterfacePatch{IfaceID: ifaceID}
	if remove {
		patch.RxRateLimiter = zeroRateLimiter()
		patch.TxRateLimiter = zeroRateLimiter()
	} else {
		patch.RxRateLimiter = rx
		patch.TxRateLimiter = tx
	}
	if err := recordBeforeAPI(v, orig, isLive(v), func() error {
		return fc.NewClient(APIPath(v.Name)).PatchNetworkInterface(patch)
	}); err != nil {
		return err
	}
	util.Outf("%s %s", v.Name, ifaceID)
	return nil
}
