package image

// Public OCI registry PULL client only (docker.io, ghcr.io, quay.io,
// any Distribution v2 registry the user names). Koto has no registry
// of its own: no push, no login/logout, no registry management.
// Anonymous pull by default; private images via env only:
// KOTO_PULL_TOKEN (bearer) or KOTO_PULL_USERNAME/KOTO_PULL_PASSWORD.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// envPullCreds returns optional pull credentials from the environment.
// No credential store, no login command.
func envPullCreds() (user, pass string, ok bool) {
	user = os.Getenv("KOTO_PULL_USERNAME")
	pass = os.Getenv("KOTO_PULL_PASSWORD")
	return user, pass, user != "" && pass != ""
}

func envPullToken() string { return os.Getenv("KOTO_PULL_TOKEN") }

func isLoopbackHost(host string) bool {
	h := host
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	h = strings.Trim(h, "[]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// slow link legitimately takes >60s (php layer stream died at the old
// 60s http.Client.Timeout). Instead: dial/TLS/header timeouts, a
// per-read idle watchdog, and per-layer retry with backoff. Completed
// layers live in the blob cache, so a retry/resume never re-downloads
// layers already fetched.
var (
	pullAttempts    = 4
	pullIdleTimeout = 30 * time.Second
	pullBackoff     = time.Second
)

func pullHTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		// Honor HTTPS_PROXY/NO_PROXY like Docker and curl; a custom
		// Transport with no Proxy field dials direct and breaks
		// pulls on proxied networks (TLS handshake garbage).
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 5 * time.Second,
	}}
}

// idleWatchdog cancels ctx when no bytes arrive for pullIdleTimeout.
type idleWatchdog struct {
	last   atomic.Int64
	cancel context.CancelFunc
	done   chan struct{}
}

func startIdleWatchdog(ctx context.Context) (context.Context, *idleWatchdog) {
	ctx, cancel := context.WithCancel(ctx)
	w := &idleWatchdog{cancel: cancel, done: make(chan struct{})}
	w.touch()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-w.done:
				return
			case <-t.C:
				if time.Since(time.Unix(0, w.last.Load())) > pullIdleTimeout {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, w
}
func (w *idleWatchdog) touch() { w.last.Store(time.Now().UnixNano()) }
func (w *idleWatchdog) stop()  { close(w.done); w.cancel() }

type idleReader struct {
	r io.Reader
	w *idleWatchdog
}

func (r idleReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.w.touch()
	}
	return n, err
}

func pullSleep(attempt int) {
	if pullBackoff > 0 {
		time.Sleep(pullBackoff << attempt)
	}
}

// PullOCINative downloads an OCI/Docker image using the standard Distribution v2 HTTP API
// into bundleDir ({bundleDir}/config.json + {bundleDir}/rootfs) with SHA256 digest checks
// and whiteout handling, without needing skopeo or umoci.
func PullOCINative(ref ImageRef, bundleDir string) error {
	_, err := pullOCINative(ref, bundleDir, humanReporter("pull"))
	return err
}

const ociManifestAccept = "application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json"

// fetchManifest GETs the manifest (resolving a multi-arch index to
// this platform's child) and returns it with its sha256 digest. No
// blobs are fetched, so this doubles as the cheap up-to-date check.
func fetchManifest(hc *http.Client, ref ImageRef) (m ociManifest, digest, token, baseURL, repo string, err error) {
	baseURL, repo = registryBaseURL(ref)
	manifestURL := fmt.Sprintf("%s/v2/%s/manifests/%s", baseURL, repo, url.PathEscape(ref.Tag))
	mBytes, token, err := ociRequest(hc, manifestURL, ociManifestAccept, ref.Registry, "")
	if err != nil {
		return m, "", token, baseURL, repo, err
	}
	if err := json.Unmarshal(mBytes, &m); err != nil {
		return m, "", token, baseURL, repo, errs.Fail(errs.ExitFailed, "decode manifest: %v", err)
	}
	if len(m.Manifests) > 0 {
		chosen := pickPlatformManifest(m.Manifests)
		if chosen == "" {
			return m, "", token, baseURL, repo, errs.Fail(errs.ExitFailed, "no matching %s/%s manifest in index", runtime.GOOS, runtime.GOARCH)
		}
		subURL := fmt.Sprintf("%s/v2/%s/manifests/%s", baseURL, repo, chosen)
		mBytes, token, err = ociRequest(hc, subURL, ociManifestAccept, ref.Registry, token)
		if err != nil {
			return m, "", token, baseURL, repo, err
		}
		m = ociManifest{}
		if err := json.Unmarshal(mBytes, &m); err != nil {
			return m, "", token, baseURL, repo, errs.Fail(errs.ExitFailed, "decode child manifest: %v", err)
		}
	}
	sum := sha256.Sum256(mBytes)
	return m, "sha256:" + hex.EncodeToString(sum[:]), token, baseURL, repo, nil
}

// remoteManifestDigest returns the current manifest digest for ref
// without downloading any layers: HEAD first (Docker-Content-Digest),
// falling back to a manifest-only GET (also resolves index -> child,
// whose digest is what pull stamps). stored short-circuits the GET
// when HEAD already proves nothing changed.
func remoteManifestDigest(ref ImageRef, stored string) (string, error) {
	baseURL, repo := registryBaseURL(ref)
	hc := pullHTTPClient()
	manifestURL := fmt.Sprintf("%s/v2/%s/manifests/%s", baseURL, repo, url.PathEscape(ref.Tag))
	if head, err := ociHeadDigest(hc, manifestURL, ref.Registry); err == nil && head != "" && head == stored {
		return head, nil
	}
	_, digest, _, _, _, err := fetchManifest(hc, ref)
	return digest, err
}

func pullOCINative(ref ImageRef, bundleDir string, rep *progressReporter) (string, error) {
	if os.Getenv("KOTO_NO_PULL") == "1" {
		return "", errs.Fail(errs.ExitHost, "pull disabled (KOTO_NO_PULL=1): image must already be in the local store")
	}
	hc := pullHTTPClient()
	m, manifestDigest, token, baseURL, repo, err := fetchManifest(hc, ref)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(filepath.Join(bundleDir, "rootfs"), 0o755); err != nil {
		return "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	if m.Config.Digest != "" {
		cfgURL := fmt.Sprintf("%s/v2/%s/blobs/%s", baseURL, repo, m.Config.Digest)
		cfgBytes, _, err := ociRequest(hc, cfgURL, "application/json", ref.Registry, token)
		if err != nil {
			return "", err
		}
		if err := verifyDigest(cfgBytes, m.Config.Digest); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(bundleDir, "config.json"), cfgBytes, 0o600); err != nil {
			return "", errs.Fail(errs.ExitFailed, "%v", err)
		}
	}

	rootfs := filepath.Join(bundleDir, "rootfs")
	var deduped int64
	cached := 0
	for idx, layer := range m.Layers {
		blobURL := fmt.Sprintf("%s/v2/%s/blobs/%s", baseURL, repo, layer.Digest)
		short := util.ShortDigest(layer.Digest)
		layerStart := time.Now()
		// Truthful cache check first: CACHED only on a verified blob-cache hit.
		if _, hit := cachedBlob(layer.Digest); hit {
			rep.emit(progressEvent{Stage: "layer", Status: "progress", Step: idx + 1, Total: len(m.Layers),
				Digest: layer.Digest, Size: layer.Size, Cached: true,
				Message: fmt.Sprintf("=> CACHED %s %s", short, formatElapsed(0))})
		} else {
			rep.emit(progressEvent{Stage: "layer", Status: "progress", Step: idx + 1, Total: len(m.Layers),
				Digest: layer.Digest, Size: layer.Size,
				Message: fmt.Sprintf("=> downloading %s %s / %s", short, formatTransferSize(0), formatTransferSize(layer.Size))})
		}
		wasCached, err := fetchAndExtractLayer(hc, blobURL, layer.Digest, ref.Registry, token, rootfs)
		if err != nil {
			return "", err
		}
		if wasCached {
			cached++
			deduped += layer.Size
		} else {
			rep.emit(progressEvent{Stage: "layer", Status: "progress", Step: idx + 1, Total: len(m.Layers),
				Digest: layer.Digest, Size: layer.Size,
				Message: fmt.Sprintf("=> downloading %s %s / %s %s", short, formatTransferSize(layer.Size), formatTransferSize(layer.Size), formatElapsed(time.Since(layerStart)))})
		}
		rep.emit(progressEvent{Stage: "layer", Status: "progress", Step: idx + 1, Total: len(m.Layers),
			Digest: layer.Digest, Size: layer.Size, DedupedBytes: deduped, CachedLayers: cached,
			ElapsedMs: time.Since(layerStart).Milliseconds(),
			Message:   fmt.Sprintf("=> extracting %s %s", short, formatElapsed(time.Since(layerStart)))})
	}
	if deduped > 0 {
		rep.emit(progressEvent{Stage: "dedup", Status: "completed", DedupedBytes: deduped, CachedLayers: cached,
			Message: fmt.Sprintf("=> dedup: %d/%d layers already present, %s not downloaded", cached, len(m.Layers), util.HumanSize(deduped))})
	}
	return manifestDigest, nil
}

// blobCachePath is the content-addressed layer store:
// $KOTO_HOME/blobs/sha256/<hex> — one physical file per layer digest,
// shared by every image that uses the layer.
func blobCachePath(digest string) string {
	hexPart := strings.TrimPrefix(digest, "sha256:")
	return state.StatePath("blobs", "sha256", hexPart)
}

// cachedBlob returns the cache path when the blob is present and its
// digest verifies; a corrupt/partial entry is removed (resumable
// pull: partial downloads never poison the cache).
func cachedBlob(digest string) (string, bool) {
	if digest == "" {
		return "", false
	}
	path := blobCachePath(digest)
	actual, err := util.SHA256File(path)
	if err != nil {
		return "", false
	}
	if actual != digest {
		_ = os.Remove(path)
		return "", false
	}
	return path, true
}

func registryBaseURL(ref ImageRef) (baseURL, repo string) {
	host := ref.Registry
	repo = ref.Repo
	if host == "" || host == "docker.io" {
		host = "registry-1.docker.io"
		if !strings.Contains(repo, "/") {
			repo = "library/" + repo
		}
	}
	scheme := "https"
	if strings.HasPrefix(host, "http://") {
		scheme = "http"
		host = strings.TrimPrefix(host, "http://")
	} else if strings.HasPrefix(host, "https://") {
		host = strings.TrimPrefix(host, "https://")
	} else if isLoopbackHost(host) || insecureRegistryAllowed(host) {
		scheme = "http"
	}
	host = strings.TrimRight(host, "/")
	return scheme + "://" + host, repo
}

func ociRequest(hc *http.Client, targetURL, accept, credHost, bearer string) ([]byte, string, error) {
	var lastErr error
	for attempt := 0; attempt < pullAttempts; attempt++ {
		data, tok, err := ociRequestOnce(hc, targetURL, accept, credHost, bearer)
		if err == nil {
			return data, tok, nil
		}
		lastErr = err
		if tok != "" {
			bearer = tok
		}
		if !retryablePullErr(err) {
			break
		}
		pullSleep(attempt)
	}
	return nil, bearer, lastErr
}

func retryablePullErr(err error) bool {
	msg := err.Error()
	for _, code := range []string{"HTTP 400", "HTTP 401", "HTTP 403", "HTTP 404"} {
		if strings.Contains(msg, code) {
			return false
		}
	}
	return true
}

// ociHeadDigest HEADs a manifest and returns Docker-Content-Digest
// ("" when the registry does not send it; caller falls back to GET).
func ociHeadDigest(hc *http.Client, targetURL, credHost string) (string, error) {
	_, _, digest, err := ociRequestMethod(hc, http.MethodHead, targetURL, ociManifestAccept, credHost, "")
	return digest, err
}

func ociRequestOnce(hc *http.Client, targetURL, accept, credHost, bearer string) ([]byte, string, error) {
	data, bearer, _, err := ociRequestMethod(hc, http.MethodGet, targetURL, accept, credHost, bearer)
	return data, bearer, err
}

// ociRequestMethod is one registry request (GET or HEAD) with the
// bearer-token dance; returns body, bearer token, and the
// Docker-Content-Digest header when present.
func ociRequestMethod(hc *http.Client, method, targetURL, accept, credHost, bearer string) ([]byte, string, string, error) {
	do := func(tok string) (*http.Response, error) {
		req, err := http.NewRequest(method, targetURL, nil)
		if err != nil {
			return nil, errs.Fail(errs.ExitFailed, "%v", err)
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if tok == "" {
			tok = envPullToken()
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		} else if u, pw, ok := envPullCreds(); ok && credHost != "" {
			req.SetBasicAuth(u, pw)
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, errs.Fail(errs.ExitHost, "registry %s: %v", targetURL, err)
		}
		return resp, nil
	}
	resp, err := do(bearer)
	if err != nil {
		return nil, bearer, "", err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		authHdr := resp.Header.Get("WWW-Authenticate")
		_ = resp.Body.Close()
		newTok, terr := fetchBearerToken(hc, authHdr, credHost)
		if terr != nil {
			return nil, bearer, "", terr
		}
		bearer = newTok
		resp, err = do(bearer)
		if err != nil {
			return nil, bearer, "", err
		}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, bearer, "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	if resp.StatusCode >= 300 {
		return nil, bearer, "", errs.Fail(errs.ExitFailed, "registry HTTP %d for %s: %s", resp.StatusCode, targetURL, strings.TrimSpace(string(data)))
	}
	return data, bearer, resp.Header.Get("Docker-Content-Digest"), nil
}

func fetchBearerToken(hc *http.Client, hdr, credHost string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(hdr), "bearer ") {
		return "", errs.Fail(errs.ExitFailed, "registry auth challenge unsupported: %s", hdr)
	}
	params := map[string]string{}
	for _, part := range strings.Split(hdr[7:], ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok {
			params[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	realm := params["realm"]
	if realm == "" {
		return "", errs.Fail(errs.ExitFailed, "registry auth challenge missing realm")
	}
	u, err := url.Parse(realm)
	if err != nil {
		return "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	q := u.Query()
	if params["service"] != "" {
		q.Set("service", params["service"])
	}
	if params["scope"] != "" {
		q.Set("scope", params["scope"])
	}
	u.RawQuery = q.Encode()
	req, _ := http.NewRequest("GET", u.String(), nil)
	if user, tok, ok := envPullCreds(); ok && credHost != "" {
		req.SetBasicAuth(user, tok)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", errs.Fail(errs.ExitHost, "token endpoint: %v", err)
	}
	defer resp.Body.Close()
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", errs.Fail(errs.ExitFailed, "token decode: %v", err)
	}
	if body.Token != "" {
		return body.Token, nil
	}
	return body.AccessToken, nil
}

func downloadAndExtractLayer(hc *http.Client, blobURL, expectedDigest, credHost, bearer, rootfs string) error {
	_, err := fetchAndExtractLayer(hc, blobURL, expectedDigest, credHost, bearer, rootfs)
	return err
}

// fetchAndExtractLayer extracts a layer, downloading it into the
// content-addressed blob cache only when absent. Returns cached=true
// when no network download happened.
type extractError struct{ err error }

func wrapExtract(err error) error {
	if err == nil {
		return nil
	}
	return extractError{err}
}

func (e extractError) Error() string { return e.err.Error() }

func fetchAndExtractLayer(hc *http.Client, blobURL, expectedDigest, credHost, bearer, rootfs string) (bool, error) {
	var lastErr error
	for attempt := 0; attempt < pullAttempts; attempt++ {
		cached, err := fetchAndExtractLayerOnce(hc, blobURL, expectedDigest, credHost, bearer, rootfs)
		if err == nil {
			return cached, nil
		}
		lastErr = err
		var ee extractError
		if errors.As(err, &ee) || !retryablePullErr(err) {
			break
		}
		// Completed layers are in the blob cache; only this layer retries.
		pullSleep(attempt)
	}
	return false, lastErr
}

func fetchAndExtractLayerOnce(hc *http.Client, blobURL, expectedDigest, credHost, bearer, rootfs string) (bool, error) {
	if path, ok := cachedBlob(expectedDigest); ok {
		return true, wrapExtract(extractBlobFile(path, rootfs))
	}
	ctx, watchdog := startIdleWatchdog(context.Background())
	defer watchdog.stop()
	req, err := http.NewRequestWithContext(ctx, "GET", blobURL, nil)
	if err != nil {
		return false, errs.Fail(errs.ExitFailed, "%v", err)
	}
	if bearer == "" {
		bearer = envPullToken()
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	} else if u, tok, ok := envPullCreds(); ok && credHost != "" {
		req.SetBasicAuth(u, tok)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return false, errs.Fail(errs.ExitHost, "download layer: %v", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		authHdr := resp.Header.Get("WWW-Authenticate")
		_ = resp.Body.Close()
		if strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
			newTok, terr := fetchBearerToken(hc, authHdr, credHost)
			if terr != nil {
				return false, terr
			}
			req2, _ := http.NewRequestWithContext(ctx, "GET", blobURL, nil)
			req2.Header.Set("Authorization", "Bearer "+newTok)
			resp, err = hc.Do(req2)
			if err != nil {
				return false, errs.Fail(errs.ExitHost, "download layer: %v", err)
			}
		} else {
			return false, errs.Fail(errs.ExitFailed, "download layer HTTP 401 from %s (private image? set KOTO_PULL_TOKEN or KOTO_PULL_USERNAME/KOTO_PULL_PASSWORD)", credHost)
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return false, errs.Fail(errs.ExitFailed, "download layer HTTP %d", resp.StatusCode)
	}
	cachePath := blobCachePath(expectedDigest)
	if expectedDigest == "" {
		cachePath = filepath.Join(os.TempDir(), "koto-layer-uncached")
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		return false, errs.Fail(errs.ExitFailed, "%v", err)
	}
	tmpBlob, err := os.CreateTemp(filepath.Dir(cachePath), ".partial-*")
	if err != nil {
		return false, errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.Remove(tmpBlob.Name()) // partial download cleanup
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmpBlob, hasher), idleReader{resp.Body, watchdog}); err != nil {
		tmpBlob.Close()
		return false, errs.Fail(errs.ExitFailed, "stream layer: %v", err)
	}
	if expectedDigest != "" {
		actual := "sha256:" + hex.EncodeToString(hasher.Sum(nil))
		if actual != expectedDigest {
			tmpBlob.Close()
			return false, errs.Fail(errs.ExitFailed, "layer digest mismatch: want %s, got %s", expectedDigest, actual)
		}
	}
	tmpName := tmpBlob.Name()
	tmpBlob.Close()
	if expectedDigest != "" {
		// Publish into the shared cache atomically; if another pull
		// raced us, keep the existing single copy.
		if _, err := os.Stat(cachePath); err == nil {
			_ = os.Remove(tmpName)
		} else if err := os.Rename(tmpName, cachePath); err != nil {
			return false, errs.Fail(errs.ExitFailed, "cache layer: %v", err)
		} else {
			_ = os.Chmod(cachePath, 0o600)
		}
		return false, wrapExtract(extractBlobFile(cachePath, rootfs))
	}
	defer os.Remove(tmpName)
	return false, wrapExtract(extractBlobFile(tmpName, rootfs))
}

// extractBlobFile extracts a (possibly gzipped) layer tar from disk.

// insecureRegistryAllowed: KOTO_INSECURE_REGISTRY=1 allows HTTP only for
// loopback; a comma list names exact hosts allowed over HTTP.
func insecureRegistryAllowed(host string) bool {
	v := os.Getenv("KOTO_INSECURE_REGISTRY")
	if v == "" {
		return false
	}
	if v == "1" {
		return isLoopbackHost(host)
	}
	for _, h := range strings.Split(v, ",") {
		if strings.TrimSpace(h) == host {
			return true
		}
	}
	return false
}
