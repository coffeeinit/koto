package util

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// MaxMemoryMiB is koto's guest-memory cap (1 TiB). Firecracker
// itself takes mem_size_mib as a host-sized integer, so without a
// cap a typo like 999999999 sails through every layer and only
// fails as an opaque allocation error at boot.
const MaxMemoryMiB = 1 << 20

// MaxMemoryMiBAarch64 is Firecracker's aarch64 guest-memory ceiling:
// arch/aarch64/layout.rs DRAM_MEM_MAX_SIZE = 0x00FF_8000_0000
// (1022 GiB). Above it Firecracker rejects the machine config, so
// koto rejects it earlier naming the field. x86_64 upstream allows
// up to usize::MAX, so koto's sane cap (MaxMemoryMiB) applies there.
const MaxMemoryMiBAarch64 = 1022 << 10

// MaxMemoryMiBForArch returns the mem_size_mib cap for a GOARCH-style
// arch name ("arm64"/"aarch64" get the Firecracker aarch64 ceiling,
// everything else koto's sane cap).
func MaxMemoryMiBForArch(arch string) int {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "arm64", "aarch64":
		return MaxMemoryMiBAarch64
	default:
		return MaxMemoryMiB
	}
}

var sizeRe = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)\s*([a-zA-Z]*)$`)

// ParseSize accepts 1g, 1GiB, 512m, 256MiB, 1024 (bytes), 1.5g.
func ParseSize(s string) (int64, error) {
	m := sizeRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, errs.Fail(errs.ExitUsage, "invalid size %q (examples: 512m, 1g, 1GiB, 256MiB)", s)
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil || n <= 0 {
		return 0, errs.Fail(errs.ExitUsage, "invalid size %q", s)
	}
	mult := map[string]float64{
		"":  1,
		"b": 1,
		"k": 1 << 10, "kb": 1 << 10, "kib": 1 << 10,
		"m": 1 << 20, "mb": 1 << 20, "mib": 1 << 20,
		"g": 1 << 30, "gb": 1 << 30, "gib": 1 << 30,
		"t": 1 << 40, "tb": 1 << 40, "tib": 1 << 40,
	}
	f, ok := mult[strings.ToLower(m[2])]
	if !ok {
		return 0, errs.Fail(errs.ExitUsage, "invalid size unit %q", m[2])
	}
	if n*f > float64(1<<62) {
		return 0, errs.Fail(errs.ExitUsage, "invalid size %q (too large)", s)
	}
	return int64(n * f), nil
}

// ParseMemory reads a memory value in MiB. A plain number means MiB ("--memory 256").
func ParseMemory(s string) (int, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil {
		if n <= 0 {
			return 0, errs.Fail(errs.ExitUsage, "invalid memory %q", s)
		}
		if n > MaxMemoryMiB {
			return 0, errs.Fail(errs.ExitUsage, "memory %q is too large (maximum %dMiB)", s, MaxMemoryMiB)
		}
		return n, nil
	}
	b, err := ParseSize(s)
	if err != nil {
		return 0, err
	}
	mib := b >> 20
	if mib < 16 {
		return 0, errs.Fail(errs.ExitUsage, "memory %q is too small (minimum 16MiB)", s)
	}
	if mib > MaxMemoryMiB {
		return 0, errs.Fail(errs.ExitUsage, "memory %q is too large (maximum %dMiB)", s, MaxMemoryMiB)
	}
	return int(mib), nil
}

// HumanSize formats a byte count such as 1.5MB.
func HumanSize(b int64) string {
	const unit = 1024
	if b < unit {
		return strconv.FormatInt(b, 10) + "B"
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return strconv.FormatFloat(float64(b)/float64(div), 'f', 1, 64) + string("KMGTPE"[exp]) + "B"
}
