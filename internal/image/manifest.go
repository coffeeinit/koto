package image

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// ManifestCmd implements `koto manifest inspect REF` and
// `koto manifest create REF MANIFEST...` (Docker manifest equivalent,
// added before the v1 CLI freeze): inspect prints the registry
// manifest/index JSON; create pushes an OCI image index referencing
// existing manifests (multi-arch list) under REF.
func ManifestCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageManifest)
	}
	switch rest[0] {
	case "inspect":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageManifest)
		}
		ref, err := ResolvePullRef(rest[1])
		if err != nil {
			return err
		}
		data, _, err := fetchManifestRaw(ref, ref.Tag)
		if err != nil {
			return err
		}
		var pretty bytes.Buffer
		if json.Indent(&pretty, data, "", "  ") == nil {
			util.Outf("%s", pretty.String())
		} else {
			util.Outf("%s", string(data))
		}
		return nil
	case "create":
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageManifest)
		}
		target, err := ResolveRegistryRef(rest[1])
		if err != nil {
			return err
		}
		var manifests []any
		for _, arg := range rest[2:] {
			name, digest, _ := strings.Cut(arg, "@")
			ref, err := ResolvePullRef(name)
			if err != nil {
				return err
			}
			lookup := digest
			if lookup == "" {
				lookup = ref.Tag
			}
			data, gotDigest, err := fetchManifestRaw(ref, lookup)
			if err != nil {
				return err
			}
			if digest == "" {
				digest = gotDigest
			}
			mediaType := "application/vnd.oci.image.manifest.v1+json"
			var probe struct {
				MediaType string `json:"mediaType"`
			}
			if json.Unmarshal(data, &probe) == nil && probe.MediaType != "" {
				mediaType = probe.MediaType
			}
			manifests = append(manifests, map[string]any{
				"mediaType": mediaType, "digest": digest, "size": len(data),
			})
		}
		index := map[string]any{
			"schemaVersion": 2,
			"mediaType":     "application/vnd.oci.image.index.v1+json",
			"manifests":     manifests,
		}
		data, _ := json.Marshal(index)
		baseURL, repo := registryBaseURL(target)
		req, err := http.NewRequest(http.MethodPut,
			baseURL+"/v2/"+repo+"/manifests/"+target.Tag, bytes.NewReader(data))
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		req.Header.Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		if u, tok, ok := state.RegistryCreds(target.Registry); ok && target.Registry != "" {
			req.SetBasicAuth(u, tok)
		}
		resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
		if err != nil {
			return errs.Fail(errs.ExitHost, "put manifest index: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			return errs.Fail(errs.ExitFailed, "put manifest index HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		util.Outf("%s  %s", target.String(), blobDigest(data))
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageManifest)
	}
}

// fetchManifest GETs a manifest/index by tag or digest, returning the
// body and its sha256 digest.
func fetchManifestRaw(ref ImageRef, refOrDigest string) ([]byte, string, error) {
	baseURL, repo := registryBaseURL(ref)
	req, err := http.NewRequest(http.MethodGet,
		baseURL+"/v2/"+repo+"/manifests/"+refOrDigest, nil)
	if err != nil {
		return nil, "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	req.Header.Set("Accept", strings.Join([]string{
		"application/vnd.oci.image.index.v1+json",
		"application/vnd.oci.image.manifest.v1+json",
		"application/vnd.docker.distribution.manifest.list.v2+json",
		"application/vnd.docker.distribution.manifest.v2+json",
	}, ", "))
	if u, tok, ok := state.RegistryCreds(ref.Registry); ok && ref.Registry != "" {
		req.SetBasicAuth(u, tok)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, "", errs.Fail(errs.ExitHost, "get manifest %s: %v", ref.String(), err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, "", errs.Fail(errs.ExitFailed, "get manifest %s HTTP %d: %s", ref.String(), resp.StatusCode, strings.TrimSpace(string(body)))
	}
	digest := resp.Header.Get("Docker-Content-Digest")
	if digest == "" {
		digest = blobDigest(body)
	}
	return body, digest, nil
}
