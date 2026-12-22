package host

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeS3 honours conditional writes when honour=true; with
// honour=false it accept-and-ignores conditions (the unsafe store
// diagnose exists to catch).
func fakeS3(t *testing.T, honour bool) (*s3Client, func() int) {
	t.Helper()
	var mu sync.Mutex
	objects := map[string]string{} // key -> etag
	deletes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodDelete:
			delete(objects, key)
			deletes++
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPut:
			etag, exists := objects[key]
			if honour && r.Header.Get("If-None-Match") == "*" && exists {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			if honour {
				if m := strings.Trim(r.Header.Get("If-Match"), `"`); m != "" && m != etag {
					w.WriteHeader(http.StatusPreconditionFailed)
					return
				}
			}
			newETag := fmt.Sprintf("etag-%d", len(objects)+len(key))
			objects[key] = newETag
			w.Header().Set("ETag", `"`+newETag+`"`)
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)
	return &s3Client{endpoint: srv.URL, region: "us-east-1", http: srv.Client()},
		func() int { mu.Lock(); defer mu.Unlock(); return deletes }
}

func TestProbeBucketHonestStore(t *testing.T) {
	c, deletes := fakeS3(t, true)
	checks, failed := probeBucket("s3://fleet/koto", c)
	if failed {
		t.Fatalf("honest store failed probe: %+v", checks)
	}
	if len(checks) != 4 {
		t.Fatalf("want 4 probe checks, got %d: %+v", len(checks), checks)
	}
	if deletes() != 1 {
		t.Fatalf("probe key not cleaned up, deletes=%d", deletes())
	}
}

func TestProbeBucketUnsafeStore(t *testing.T) {
	c, _ := fakeS3(t, false)
	checks, failed := probeBucket("s3://fleet", c)
	if !failed {
		t.Fatalf("condition-ignoring store passed probe: %+v", checks)
	}
	unsafe := 0
	for _, ch := range checks {
		if ch.Status == "fail" && strings.Contains(ch.Detail, "UNSAFE") {
			unsafe++
		}
	}
	if unsafe != 2 {
		t.Fatalf("want 2 UNSAFE fails (duplicate create + stale CAS), got %d: %+v", unsafe, checks)
	}
}

func TestParseBucketURI(t *testing.T) {
	if b, p, err := parseBucketURI("s3://fleet/a/b"); err != nil || b != "fleet" || p != "a/b" {
		t.Fatalf("got %q %q %v", b, p, err)
	}
	for _, bad := range []string{"fleet", "s3://", "gs://fleet"} {
		if _, _, err := parseBucketURI(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
