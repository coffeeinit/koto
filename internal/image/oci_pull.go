package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
	"syscall"
	"time"
	"unsafe"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

type ociDescriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	Platform  *struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
	} `json:"platform,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type ociManifest struct {
	SchemaVersion int             `json:"schemaVersion"`
	MediaType     string          `json:"mediaType"`
	Config        ociDescriptor   `json:"config"`
	Layers        []ociDescriptor `json:"layers"`
	Manifests     []ociDescriptor `json:"manifests"`
}

// Pull download tuning. No total client timeout: a large layer on a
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

func pickPlatformManifest(list []ociDescriptor) string {
	arch := runtime.GOARCH
	for _, d := range list {
		if d.Platform != nil && d.Platform.OS == "linux" && d.Platform.Architecture == arch {
			return d.Digest
		}
	}
	return list[0].Digest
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
	} else if s := savedRegistryScheme(host); s != "" {
		scheme = s
	} else if state.IsLoopbackHost(host) || insecureRegistryAllowed(host) {
		scheme = "http"
	}
	host = strings.TrimRight(host, "/")
	return scheme + "://" + host, repo
}

func savedRegistryScheme(host string) string {
	cleanHost := strings.TrimRight(host, "/")
	for _, entry := range loadRegistries() {
		u := strings.TrimRight(strings.TrimSpace(entry.URL), "/")
		if strings.HasPrefix(u, "http://") && strings.TrimPrefix(u, "http://") == cleanHost {
			return "http"
		}
		if strings.HasPrefix(u, "https://") && strings.TrimPrefix(u, "https://") == cleanHost {
			return "https"
		}
	}
	return ""
}

// PushOCINative uploads an OCI config blob, tar layer blob, and image manifest to a Distribution v2 registry.
func PushOCINative(ref ImageRef, layerTar, cfgData []byte, annotationRef string) (string, error) {
	baseURL, repo := registryBaseURL(ref)
	hc := &http.Client{Timeout: 120 * time.Second}

	uploadBlob := func(payload []byte) (string, int64, error) {
		sum := sha256.Sum256(payload)
		digest := "sha256:" + hex.EncodeToString(sum[:])

		startURL := fmt.Sprintf("%s/v2/%s/blobs/uploads/", baseURL, repo)
		req, err := http.NewRequest(http.MethodPost, startURL, nil)
		if err != nil {
			return "", 0, errs.Fail(errs.ExitFailed, "%v", err)
		}
		if u, tok, ok := state.RegistryCreds(ref.Registry); ok && ref.Registry != "" {
			req.SetBasicAuth(u, tok)
		}
		resp, err := hc.Do(req)
		if err != nil {
			return "", 0, errs.Fail(errs.ExitHost, "registry %s: %v", startURL, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			return "", 0, errs.Fail(errs.ExitFailed, "start blob upload HTTP %d", resp.StatusCode)
		}
		loc := resp.Header.Get("Location")
		if loc == "" {
			return "", 0, errs.Fail(errs.ExitFailed, "registry missing upload Location header")
		}
		if !strings.HasPrefix(loc, "http://") && !strings.HasPrefix(loc, "https://") {
			if !strings.HasPrefix(loc, "/") {
				loc = "/" + loc
			}
			loc = baseURL + loc
		}
		sep := "?"
		if strings.Contains(loc, "?") {
			sep = "&"
		}
		putURL := loc + sep + "digest=" + url.QueryEscape(digest)
		putReq, err := http.NewRequest(http.MethodPut, putURL, bytes.NewReader(payload))
		if err != nil {
			return "", 0, errs.Fail(errs.ExitFailed, "%v", err)
		}
		putReq.Header.Set("Content-Type", "application/octet-stream")
		if u, tok, ok := state.RegistryCreds(ref.Registry); ok && ref.Registry != "" {
			putReq.SetBasicAuth(u, tok)
		}
		putResp, err := hc.Do(putReq)
		if err != nil {
			return "", 0, errs.Fail(errs.ExitHost, "upload blob %s: %v", digest, err)
		}
		defer putResp.Body.Close()
		if putResp.StatusCode >= 300 {
			body, _ := io.ReadAll(putResp.Body)
			return "", 0, errs.Fail(errs.ExitFailed, "upload blob HTTP %d: %s", putResp.StatusCode, strings.TrimSpace(string(body)))
		}
		return digest, int64(len(payload)), nil
	}

	layerDigest, layerSize, err := uploadBlob(layerTar)
	if err != nil {
		return "", err
	}
	cfgDigest, cfgSize, err := uploadBlob(cfgData)
	if err != nil {
		return "", err
	}

	manifest := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.image.config.v1+json",
			"digest":    cfgDigest,
			"size":      cfgSize,
		},
		"layers": []any{map[string]any{
			"mediaType": "application/vnd.oci.image.layer.v1.tar",
			"digest":    layerDigest,
			"size":      layerSize,
		}},
		"annotations": map[string]string{"org.koto.image": annotationRef},
	}
	mData, _ := json.Marshal(manifest)
	mSum := sha256.Sum256(mData)
	mDigest := "sha256:" + hex.EncodeToString(mSum[:])

	manifestURL := fmt.Sprintf("%s/v2/%s/manifests/%s", baseURL, repo, url.PathEscape(ref.Tag))
	req, err := http.NewRequest(http.MethodPut, manifestURL, bytes.NewReader(mData))
	if err != nil {
		return "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	req.Header.Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
	if u, tok, ok := state.RegistryCreds(ref.Registry); ok && ref.Registry != "" {
		req.SetBasicAuth(u, tok)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", errs.Fail(errs.ExitHost, "put manifest %s: %v", manifestURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return "", errs.Fail(errs.ExitFailed, "put manifest HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return mDigest, nil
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
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		} else if u, pw, ok := state.RegistryCreds(credHost); ok && credHost != "" {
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
	if user, tok, ok := state.RegistryCreds(credHost); ok && credHost != "" {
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

func verifyDigest(data []byte, expected string) error {
	if expected == "" {
		return nil
	}
	sum := sha256.Sum256(data)
	actual := "sha256:" + hex.EncodeToString(sum[:])
	if actual != expected {
		return errs.Fail(errs.ExitFailed, "digest mismatch: expected %s, got %s", expected, actual)
	}
	return nil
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
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	} else if u, tok, ok := state.RegistryCreds(credHost); ok && credHost != "" {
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
			return false, errs.Fail(errs.ExitFailed, "download layer HTTP 401 (run koto registry login %s)", credHost)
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
func extractBlobFile(path, rootfs string) error {
	f, err := os.Open(path)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer f.Close()
	var rdr io.Reader = f
	magic := make([]byte, 2)
	n, _ := f.Read(magic)
	_, _ = f.Seek(0, io.SeekStart)
	if n == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, gerr := gzip.NewReader(f)
		if gerr != nil {
			return errs.Fail(errs.ExitFailed, "gzip layer: %v", gerr)
		}
		defer gz.Close()
		rdr = gz
	}
	return extractOCITar(rdr, rootfs)
}

// tarPerm converts a tar header mode to a plain permission mask.
// Header modes may carry unix file-type bits (0o41777 for a sticky
// dir), setuid/setgid/sticky bits (0o1777), or Go FileMode type bits
// (os.ModeSticky); os.Root.MkdirAll/OpenFile reject anything beyond
// 0o777 with "unsupported file mode". Perm() strips all of it;
// applyTarMeta's chmod restores setuid/setgid/sticky afterwards.
func tarPerm(mode int64) os.FileMode {
	if p := os.FileMode(mode).Perm(); p != 0 {
		return p
	}
	return 0o755
}

func extractOCITar(r io.Reader, rootfs string) error {
	root, err := os.OpenRoot(rootfs)
	if err != nil {
		return fmt.Errorf("open OCI rootfs: %w", err)
	}
	defer root.Close()

	return extractOCITarFromRoot(r, root)
}

func extractOCITarFromRoot(r io.Reader, root *os.Root) error {
	tr := tar.NewReader(r)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errs.Fail(errs.ExitFailed, "tar layer: %v", err)
		}

		rel, err := util.SafeArchivePath(hdr.Name)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "unsafe OCI layer path: %v", err)
		}
		if rel == "." {
			continue
		}

		base := filepath.Base(rel)
		dir := filepath.Dir(rel)

		// OCI opaque whiteout: remove all lower-layer entries in this directory.
		if base == ".wh..wh..opq" {
			if rdir, rerr := util.ResolveInRoot(root, dir, true); rerr == nil {
				dir = rdir
			}
			f, err := root.Open(dir)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return fmt.Errorf("open opaque whiteout directory %s: %w", dir, err)
			}

			entries, readErr := f.ReadDir(-1)
			closeErr := f.Close()
			if readErr != nil {
				return fmt.Errorf("read opaque whiteout directory %s: %w", dir, readErr)
			}
			if closeErr != nil {
				return closeErr
			}

			for _, entry := range entries {
				target := filepath.Join(dir, entry.Name())
				if err := root.RemoveAll(target); err != nil {
					return fmt.Errorf("apply opaque whiteout %s: %w", target, err)
				}
			}
			continue
		}

		// OCI normal whiteout: remove the matching lower-layer entry.
		if strings.HasPrefix(base, ".wh.") {
			targetName := strings.TrimPrefix(base, ".wh.")
			if targetName == "" || targetName == "." || targetName == ".." {
				return fmt.Errorf("invalid OCI whiteout: %s", rel)
			}

			target := filepath.Join(dir, targetName)
			if rtarget, rerr := util.ResolveInRoot(root, target, false); rerr == nil {
				target = rtarget
			}
			if err := root.RemoveAll(target); err != nil {
				return fmt.Errorf("apply whiteout %s: %w", target, err)
			}
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if rrel, rerr := util.ResolveInRoot(root, rel, true); rerr == nil {
				rel = rrel
			}
			if err := root.MkdirAll(rel, tarPerm(hdr.Mode)); err != nil {
				// Belt and braces: never let a mode quirk break a
				// pull (alpine tmp/ 0o1777); chmod restores bits.
				if err2 := root.MkdirAll(rel, 0o755); err2 != nil {
					return fmt.Errorf("create OCI directory %s (mode %#o): %w", rel, hdr.Mode, err)
				}
			}
			applyTarMeta(root, rel, hdr)

		case tar.TypeSymlink:
			if rrel, rerr := util.EnsureParentInRoot(root, rel); rerr != nil {
				return fmt.Errorf("create symlink parent %s: %w", rel, rerr)
			} else {
				rel = rrel
			}
			if err := root.RemoveAll(rel); err != nil {
				return fmt.Errorf("replace symlink %s: %w", rel, err)
			}
			// Preserve the link target as image data. os.Root prevents later
			// extraction operations from following it outside rootfs.
			if err := root.Symlink(hdr.Linkname, rel); err != nil {
				return fmt.Errorf("create OCI symlink %s: %w", rel, err)
			}

		case tar.TypeLink:
			target, err := util.SafeArchivePath(hdr.Linkname)
			if err != nil || target == "." {
				return fmt.Errorf("unsafe OCI hard-link target %q", hdr.Linkname)
			}

			if rtarget, rerr := util.ResolveInRoot(root, target, true); rerr == nil {
				target = rtarget
			}
			info, err := root.Stat(target)
			if err != nil {
				return fmt.Errorf("OCI hard-link target %s: %w", target, err)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("OCI hard-link target is not a regular file: %s", target)
			}

			if rrel, rerr := util.EnsureParentInRoot(root, rel); rerr != nil {
				return rerr
			} else {
				rel = rrel
			}
			if err := root.RemoveAll(rel); err != nil {
				return err
			}
			if err := root.Link(target, rel); err != nil {
				return fmt.Errorf("create OCI hard link %s: %w", rel, err)
			}

		case tar.TypeReg, tar.TypeRegA:
			if rrel, rerr := util.EnsureParentInRoot(root, rel); rerr != nil {
				return fmt.Errorf("create OCI file parent %s: %w", rel, rerr)
			} else {
				rel = rrel
			}
			// A regular file replacing a symlink must not write
			// through it (absolute targets escape os.Root).
			if info, lerr := root.Lstat(rel); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
				_ = root.RemoveAll(rel)
			}

			f, err := root.OpenFile(
				rel,
				os.O_CREATE|os.O_WRONLY|os.O_TRUNC,
				tarPerm(hdr.Mode),
			)
			if err != nil {
				return fmt.Errorf("write OCI file %s: %w", rel, err)
			}

			copyErr := copySparse(f, tr)
			closeErr := f.Close()

			if copyErr != nil {
				return fmt.Errorf("extract OCI file %s: %w", rel, copyErr)
			}
			if closeErr != nil {
				return fmt.Errorf("close OCI file %s: %w", rel, closeErr)
			}
			applyTarMeta(root, rel, hdr)
		case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			if rrel, rerr := util.EnsureParentInRoot(root, rel); rerr != nil {
				return fmt.Errorf("create device parent %s: %w", rel, rerr)
			} else {
				rel = rrel
			}
			_ = root.RemoveAll(rel)
			mode := uint32(hdr.Mode) & 0o7777
			dev := 0
			switch hdr.Typeflag {
			case tar.TypeChar:
				mode |= syscall.S_IFCHR
				dev = int(unixMkdev(uint32(hdr.Devmajor), uint32(hdr.Devminor)))
			case tar.TypeBlock:
				mode |= syscall.S_IFBLK
				dev = int(unixMkdev(uint32(hdr.Devmajor), uint32(hdr.Devminor)))
			case tar.TypeFifo:
				mode |= syscall.S_IFIFO
			}
			// Device nodes need privilege on the host; inside the guest
			// devtmpfs provides /dev anyway. Skip with a clear note
			// rather than failing the whole conversion.
			if err := syscall.Mknod(filepath.Join(root.Name(), rel), mode, dev); err != nil {
				fmt.Fprintf(os.Stderr, "warning: skipping device node %s (%v); guest devtmpfs provides /dev at boot\n", rel, err)
			} else {
				applyTarMeta(root, rel, hdr)
			}
		default:
			return fmt.Errorf("unsupported OCI layer entry type %d for %s: cannot convert faithfully; report this image", hdr.Typeflag, rel)
		}
	}
}

// applyTarMeta preserves ownership (when privileged) and xattrs from
// PAX records (SCHILY.xattr.*). Best-effort: unprivileged extraction
// keeps modes, which is what squashfs packing records.
func applyTarMeta(root *os.Root, rel string, hdr *tar.Header) {
	// Ownership first: chown clears setuid/setgid bits.
	if os.Geteuid() == 0 {
		_ = root.Chown(rel, hdr.Uid, hdr.Gid)
	}
	// Preserve setuid/setgid/sticky (OpenFile rejects them at create).
	_ = syscall.Chmod(filepath.Join(root.Name(), rel), uint32(hdr.Mode)&0o7777)
	for k, v := range hdr.PAXRecords {
		if name, ok := strings.CutPrefix(k, "SCHILY.xattr."); ok {
			_ = lsetxattr(filepath.Join(root.Name(), rel), name, []byte(v))
		}
	}
}

func unixMkdev(major, minor uint32) uint64 {
	return uint64(major&0xfff)<<8 | uint64(minor&0xff) | uint64(minor&^0xff)<<12 | uint64(major&^0xfff)<<32
}

// copySparse copies, seeking over all-zero blocks so sparse files in
// layers stay sparse on disk (and pack smaller).
func copySparse(dst *os.File, src io.Reader) error {
	buf := make([]byte, 64<<10)
	var pending int64
	for {
		n, err := src.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			zero := true
			for _, b := range chunk {
				if b != 0 {
					zero = false
					break
				}
			}
			if zero {
				pending += int64(n)
			} else {
				if pending > 0 {
					if _, serr := dst.Seek(pending, io.SeekCurrent); serr != nil {
						return serr
					}
					pending = 0
				}
				if _, werr := dst.Write(chunk); werr != nil {
					return werr
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if pending > 0 {
		// Extend to full size without allocating the zero tail.
		cur, err := dst.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		return dst.Truncate(cur + pending)
	}
	return nil
}

// lsetxattr via raw syscall (no x/sys dependency; slim binary).
func lsetxattr(path, name string, value []byte) error {
	num := uintptr(189) // amd64 SYS_LSETXATTR
	if runtime.GOARCH == "arm64" {
		num = 6
	}
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	n, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	var vp unsafe.Pointer
	if len(value) > 0 {
		vp = unsafe.Pointer(&value[0])
	}
	_, _, errno := syscall.Syscall6(num, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(n)),
		uintptr(vp), uintptr(len(value)), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// insecureRegistryAllowed: KOTO_INSECURE_REGISTRY=1 allows HTTP only for
// loopback; a comma list names exact hosts allowed over HTTP.
func insecureRegistryAllowed(host string) bool {
	v := os.Getenv("KOTO_INSECURE_REGISTRY")
	if v == "" {
		return false
	}
	if v == "1" {
		return state.IsLoopbackHost(host)
	}
	for _, h := range strings.Split(v, ",") {
		if strings.TrimSpace(h) == host {
			return true
		}
	}
	return false
}
