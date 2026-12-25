package fc

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestVersionGate(t *testing.T) {
	for _, tc := range []struct {
		in       string
		wantErr  bool
		wantWarn bool
	}{
		{"1.19.0", false, false},
		{"v1.19.1", false, false},
		{"Firecracker v1.19.0", false, false},
		{"1.18.0", true, false},
		{"0.25.0", true, false},
		{"", true, false},
		{"garbage", true, false},
		{"1.20.0", false, true},
		{"2.0.0", false, true},
	} {
		warn, err := CheckVersionString(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("CheckVersionString(%q) err=%v wantErr=%v", tc.in, err, tc.wantErr)
		}
		if (warn != "") != tc.wantWarn {
			t.Errorf("CheckVersionString(%q) warn=%q wantWarn=%v", tc.in, warn, tc.wantWarn)
		}
		if err != nil && !strings.Contains(err.Error(), "1.19") {
			t.Errorf("error must name required version: %v", err)
		}
	}
}

func TestDriveCacheDefaultAndCanonicalID(t *testing.T) {
	var seen []capturedRequest
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		seen = append(seen, req)
		return http.StatusNoContent, ""
	})
	c := NewClient(sock)
	if err := c.PutDrive(Drive{DriveID: "api-data", PathOnHost: "/tmp/d.img"}); err != nil {
		t.Fatal(err)
	}
	if err := c.PutDrive(Drive{DriveID: "ro1", PathOnHost: "/tmp/r.img", IsReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.PutDrive(Drive{DriveID: "rw1", PathOnHost: "/tmp/w.img", CacheType: "Unsafe"}); err != nil {
		t.Fatal(err)
	}
	if seen[0].Path != "/drives/api_data" || seen[0].Body["drive_id"] != "api_data" || seen[0].Body["cache_type"] != "Writeback" {
		t.Fatalf("rw drive = %+v, want canonical id + Writeback", seen[0])
	}
	if seen[1].Body["cache_type"] != "Unsafe" {
		t.Fatalf("ro drive cache = %v, want Unsafe", seen[1].Body["cache_type"])
	}
	if seen[2].Body["cache_type"] != "Unsafe" {
		t.Fatalf("explicit Unsafe must stick: %v", seen[2].Body["cache_type"])
	}
	if DefaultCacheType(false, "") != "Writeback" || DefaultCacheType(true, "") != "Unsafe" || DefaultCacheType(false, "Unsafe") != "Unsafe" {
		t.Fatal("DefaultCacheType mismatch")
	}
}

func TestSnapshotSyncDefaultTrue(t *testing.T) {
	var seen []capturedRequest
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		seen = append(seen, req)
		return http.StatusNoContent, ""
	})
	c := NewClient(sock)
	if err := c.CreateSnapshot(SnapshotCreateParams{SnapshotPath: "/tmp/s", MemFilePath: "/tmp/m"}); err != nil {
		t.Fatal(err)
	}
	no := false
	if err := c.CreateSnapshot(SnapshotCreateParams{SnapshotPath: "/tmp/s", MemFilePath: "/tmp/m", SyncSnapshotFiles: &no}); err != nil {
		t.Fatal(err)
	}
	if seen[0].Body["sync_snapshot_files"] != true {
		t.Fatalf("sync default = %v, want true", seen[0].Body["sync_snapshot_files"])
	}
	if seen[1].Body["sync_snapshot_files"] != false {
		t.Fatalf("explicit false = %v", seen[1].Body["sync_snapshot_files"])
	}
}

func TestGracefulUnplugPollsUntilGone(t *testing.T) {
	oldTimeout, oldInterval := UnplugPollTimeout, UnplugPollInterval
	UnplugPollTimeout, UnplugPollInterval = 2*time.Second, time.Millisecond
	defer func() { UnplugPollTimeout, UnplugPollInterval = oldTimeout, oldInterval }()
	polls := 0
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		if req.Method == "GET" && req.Path == "/vm/config" {
			polls++
			if polls < 3 {
				return http.StatusOK, `{"drives":[{"drive_id":"d0","is_root_device":false}]}`
			}
			return http.StatusOK, `{"drives":[]}`
		}
		return http.StatusNoContent, ""
	})
	if err := NewClient(sock).DeleteDrive("d0", false); err != nil {
		t.Fatal(err)
	}
	if polls < 3 {
		t.Fatalf("polls=%d, want >=3 (waited for guest release)", polls)
	}
}

func TestGracefulUnplugTimeoutIsClearError(t *testing.T) {
	oldTimeout, oldInterval := UnplugPollTimeout, UnplugPollInterval
	UnplugPollTimeout, UnplugPollInterval = 20*time.Millisecond, time.Millisecond
	defer func() { UnplugPollTimeout, UnplugPollInterval = oldTimeout, oldInterval }()
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		if req.Method == "GET" {
			return http.StatusOK, `{"drives":[{"drive_id":"d0","is_root_device":false}]}`
		}
		return http.StatusNoContent, ""
	})
	err := NewClient(sock).DeleteDrive("d0", false)
	if err == nil || !strings.Contains(err.Error(), "still present") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("timeout err = %v", err)
	}
	// Force does not poll.
	if err := NewClient(sock).DeleteDrive("d0", true); err != nil {
		t.Fatalf("force delete: %v", err)
	}
}

func TestSerialDefaultRateLimiter(t *testing.T) {
	var seen []capturedRequest
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		seen = append(seen, req)
		return http.StatusNoContent, ""
	})
	c := NewClient(sock)
	if err := c.PutSerial(SerialConfig{SerialOutPath: "/tmp/s.log"}); err != nil {
		t.Fatal(err)
	}
	rl, _ := seen[0].Body["rate_limiter"].(map[string]any)
	if rl == nil || rl["size"] != float64(256*1024) {
		t.Fatalf("serial default bucket = %v", seen[0].Body["rate_limiter"])
	}
	if err := c.PutSerial(SerialConfig{RateLimiter: &TokenBucket{Size: 1024, RefillTime: 1000}}); err != nil {
		t.Fatal(err)
	}
	rl, _ = seen[1].Body["rate_limiter"].(map[string]any)
	if rl["size"] != float64(1024) {
		t.Fatalf("explicit bucket replaced: %v", rl)
	}
}
