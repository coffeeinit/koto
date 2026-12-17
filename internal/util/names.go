package util

import (
	"encoding/hex"
	"crypto/rand"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidName checks a VM, volume, network or profile name.
func ValidName(kind, name string) error {
	if !nameRe.MatchString(name) {
		return errs.Fail(errs.ExitUsage, "invalid %s name %q: names are lowercase [a-z0-9._-], up to 64 chars", kind, name)
	}
	return nil
}

// RandSuffix returns n random hex characters.
func RandSuffix(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano()%100000, 16)
	}
	return hex.EncodeToString(b)[:n]
}

// ShortDigest returns the first 12 characters of a digest.
func ShortDigest(d string) string {
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

// NowStamp returns the current UTC time in RFC 3339.
func NowStamp() string { return time.Now().UTC().Format(time.RFC3339) }

// Ago turns a stamp into text such as "5 minutes ago".
func Ago(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + " seconds ago"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + " minutes ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + " hours ago"
	default:
		return strconv.Itoa(int(d.Hours()/24)) + " days ago"
	}
}
