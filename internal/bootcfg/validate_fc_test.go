package bootcfg

import (
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
)

func TestValidateConfigInputFCValidation(t *testing.T) {
	base := ConfigInput{RootfsPath: "/r.img", ConfigDrivePath: "/c.img"}
	cases := []struct {
		name   string
		mounts []MountInput
		want   string
	}{
		{"second root", []MountInput{{DriveID: "data", VolumePath: "/d.img", IsRoot: true}}, "second root"},
		{"id charset", []MountInput{{DriveID: "api-data", VolumePath: "/d.img"}}, "must match"},
		{"id reserved", []MountInput{{DriveID: "config", VolumePath: "/d.img"}}, "duplicate drive_id"},
		{"post-sanitize dup", []MountInput{
			{DriveID: "vol0", VolumePath: "/a.img"},
			{VolumePath: "/b.img"}, // effective id vol1, collides with explicit vol1 below
			{DriveID: "vol1", VolumePath: "/c.img"},
		}, "duplicate drive_id"},
		{"no source", []MountInput{{DriveID: "data", Dest: "/data"}}, "exactly one drive source"},
		{"two sources", []MountInput{{DriveID: "data", VolumePath: "/d.img", HostPath: "/srv"}}, "exactly one drive source"},
		{"num queues negative", []MountInput{{VolumePath: "/d.img", NumQueues: -1}}, "num_queues"},
		{"blk size", []MountInput{{VolumePath: "/d.img", BlkSize: 768}}, "blk_size"},
		{"discard readonly", []MountInput{{VolumePath: "/d.img", Discard: true, RO: true}}, "discard requires a writable"},
		{"discard async", []MountInput{{VolumePath: "/d.img", Discard: true, IOEngine: "Async"}}, "discard requires the Sync"},
		{"dmb odd", []MountInput{{VolumePath: "/d.img", DmbSizeMiB: 3}}, "dmb_size_mib"},
		{"rate limiter", []MountInput{{VolumePath: "/d.img",
			RateLimiter: &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: -1, RefillTime: 1000}}}}, "token bucket"},
	}
	for _, tc := range cases {
		in := base
		in.Mounts = tc.mounts
		err := validateConfigInput(in)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
	in := base
	in.RootRateLimiter = &fc.RateLimiter{}
	if err := validateConfigInput(in); err == nil {
		t.Error("empty root rate limiter accepted")
	}
}
