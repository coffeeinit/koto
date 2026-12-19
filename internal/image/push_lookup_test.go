package image

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
)

// savePushLookupImage stores one image record the way pull does:
// Registry set, DirKey under that registry.
func savePushLookupImage(t *testing.T, registry, repo, tag, id string) {
	t.Helper()
	img := &Image{
		Name: repo, Registry: registry, Tag: tag, ID: id,
		Digest: "sha256:" + id, RootfsFormat: "squashfs",
		Created: "2026-12-19T00:00:00Z",
	}
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("rootfs-"+id), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveImage(img); err != nil {
		t.Fatal(err)
	}
}

// Regression (2026-12-19): nginx:alpine pulled from docker.io showed
// in `koto images`, but `koto push localhost:5000/nginx:alpine`
// failed "not found" because push lookup never tried the docker.io
// record. The destination registry must not gate local lookup.
func TestPushLookupFindsDockerIOImage(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	savePushLookupImage(t, "docker.io", "nginx", "alpine", "aaaa1111aaaa")
	savePushLookupImage(t, "docker.io", "node", "22-alpine", "bbbb2222bbbb")

	for _, dest := range []string{"localhost:5000/nginx:alpine", "localhost:5000/node:22-alpine"} {
		ref, err := ResolveRegistryRef(dest)
		if err != nil {
			t.Fatal(err)
		}
		img, err := loadImageForPush(ref)
		if err != nil {
			t.Fatalf("loadImageForPush(%s): %v", dest, err)
		}
		if img.Registry != "docker.io" || img.Name != ref.Repo || img.Tag != ref.Tag {
			t.Fatalf("loadImageForPush(%s) = %s, want docker.io record", dest, img.Ref())
		}
	}
}

// An exact destination-registry record wins over the docker.io
// record, and docker.io wins over any other registry record.
func TestPushLookupPreferenceOrder(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	savePushLookupImage(t, "docker.io", "nginx", "alpine", "aaaa1111aaaa")
	savePushLookupImage(t, "ghcr.io", "nginx", "alpine", "cccc3333cccc")

	ref := ImageRef{Registry: "localhost:5000", Repo: "nginx", Tag: "alpine"}
	img, err := loadImageForPush(ref)
	if err != nil || img.Registry != "docker.io" {
		t.Fatalf("docker.io vs ghcr.io: img=%+v err=%v, want docker.io", img, err)
	}

	savePushLookupImage(t, "localhost:5000", "nginx", "alpine", "dddd4444dddd")
	img, err = loadImageForPush(ref)
	if err != nil || img.Registry != "localhost:5000" || img.ID != "dddd4444dddd" {
		t.Fatalf("exact vs docker.io: img=%+v err=%v, want localhost:5000 record", img, err)
	}
}

// A truly missing image still errors not found, with a pull/tag hint.
func TestPushLookupMissingImage(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	savePushLookupImage(t, "docker.io", "nginx", "alpine", "aaaa1111aaaa")

	ref := ImageRef{Registry: "localhost:5000", Repo: "myapp", Tag: "latest"}
	if _, err := loadImageForPush(ref); errs.CodeOf(err) != errs.ExitNotFound {
		t.Fatalf("loadImageForPush missing err = %v, want ExitNotFound", err)
	}
	err := PushCmd([]string{"localhost:5000/myapp:latest"})
	if errs.CodeOf(err) != errs.ExitNotFound {
		t.Fatalf("PushCmd missing err = %v, want ExitNotFound", err)
	}
	if !strings.Contains(err.Error(), "not found locally") ||
		!strings.Contains(err.Error(), "koto pull myapp:latest") {
		t.Fatalf("PushCmd missing err = %q, want pull hint", err)
	}
}

// End to end: PushCmd to a mock registry succeeds for a
// docker.io-stored image with no manual tag step.
func TestPushCmdDockerIOImageToLocalRegistry(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	savePushLookupImage(t, "docker.io", "nginx", "alpine", "aaaa1111aaaa")

	var manifestPuts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/blobs/uploads/") && r.Method == http.MethodPost:
			w.Header().Set("Location", "/v2/nginx/blobs/uploads/uuid-1")
			w.WriteHeader(http.StatusAccepted)
		case strings.Contains(r.URL.Path, "/blobs/uploads/") && r.Method == http.MethodPut:
			w.WriteHeader(http.StatusCreated)
		case strings.Contains(r.URL.Path, "/manifests/") && r.Method == http.MethodPut:
			manifestPuts++
			if r.URL.Path != "/v2/nginx/manifests/alpine" {
				t.Errorf("manifest path = %s, want /v2/nginx/manifests/alpine", r.URL.Path)
			}
			w.Header().Set("Docker-Content-Digest", "sha256:eeee5555eeee")
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")

	if err := PushCmd([]string{host + "/nginx:alpine"}); err != nil {
		t.Fatalf("PushCmd docker.io image to %s: %v", host, err)
	}
	if manifestPuts != 1 {
		t.Fatalf("manifest PUTs = %d, want 1", manifestPuts)
	}
}

// REPOSITORY column: registry prefix only for non-docker.io images.
func TestDisplayRepository(t *testing.T) {
	cases := []struct {
		registry, name, want string
	}{
		{"docker.io", "nginx", "nginx"},
		{"", "myapp", "myapp"},
		{"localhost:5000", "nginx", "localhost:5000/nginx"},
		{"ghcr.io", "coffeeinit/koto", "ghcr.io/coffeeinit/koto"},
	}
	for _, c := range cases {
		img := &Image{Name: c.name, Registry: c.registry}
		if got := displayRepository(img); got != c.want {
			t.Errorf("displayRepository(%q, %q) = %q, want %q", c.registry, c.name, got, c.want)
		}
	}
}

// Pull client must honor HTTPS_PROXY: a custom Transport without a
// Proxy field dials direct and fails TLS on proxied networks.
// (ProxyFromEnvironment caches env once per process, so this only
// asserts the field is wired, not a specific proxy value.)
func TestPullHTTPClientHonorsProxyEnv(t *testing.T) {
	tr, ok := pullHTTPClient().Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatal("pull transport Proxy is nil, want http.ProxyFromEnvironment")
	}
	req := &http.Request{URL: &url.URL{Scheme: "https", Host: "registry-1.docker.io"}}
	if _, err := tr.Proxy(req); err != nil {
		t.Fatalf("Proxy(req) err = %v", err)
	}
}
