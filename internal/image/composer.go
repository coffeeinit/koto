package image

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// php:8.3-cli-alpine ships PHP but NOT Composer, so the packer php
// provider provisions it into the builder rootfs: pinned official
// composer.phar, sha256-verified, cached in the blob store so it is
// downloaded once. Bump version+sha256 together from
// https://getcomposer.org/download/<version>/composer.phar.sha256sum
const (
	composerVersion = "2.11.4"
	composerSHA256  = "sha256:564e8ef1c09f08d3e3244b652e61379ee5153a8ea014debce0490ac9f81ec8de"
)

var composerURL = "https://getcomposer.org/download/" + composerVersion + "/composer.phar"

// ensureComposer installs /usr/local/bin/composer into the builder
// rootfs if the base image does not already provide one.
func ensureComposer(builderRootfs string, rep *progressReporter) error {
	for _, cand := range []string{"usr/local/bin/composer", "usr/bin/composer"} {
		if util.FileExists(filepath.Join(builderRootfs, cand)) {
			return nil
		}
	}
	phar, err := cachedComposerPhar(rep)
	if err != nil {
		return err
	}
	dst := filepath.Join(builderRootfs, "usr", "local", "bin", "composer")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := util.CopyFile(phar, dst, 0o755); err != nil {
		return errs.Fail(errs.ExitBuild, "install composer into builder rootfs: %v", err)
	}
	if rep != nil {
		rep.stage("builder-base", "completed", "composer "+composerVersion+" installed into builder rootfs (pinned phar, sha256 verified)")
	}
	return nil
}

func cachedComposerPhar(rep *progressReporter) (string, error) {
	dir := state.StatePath("blobs", "packer")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, "composer-"+composerVersion+".phar")
	if sum, err := util.SHA256File(dst); err == nil && sum == composerSHA256 {
		return dst, nil
	}
	if rep != nil {
		rep.stage("builder-base", "progress", "php builder base has no composer; fetching pinned composer "+composerVersion+" phar (one-time, cached)...")
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		if err := downloadComposer(dst); err != nil {
			lastErr = err
			continue
		}
		sum, err := util.SHA256File(dst)
		if err != nil {
			lastErr = err
			continue
		}
		if sum != composerSHA256 {
			_ = os.Remove(dst)
			return "", errs.Fail(errs.ExitBuild, "composer phar sha256 mismatch: got %s want %s (refusing unverified download from %s)", sum, composerSHA256, composerURL)
		}
		return dst, nil
	}
	return "", errs.Fail(errs.ExitBuild, "fetch composer %s from %s: %v (check network, or set KOTO_BUILDER_ROOTFS to a php rootfs that already has composer)", composerVersion, composerURL, lastErr)
}

func downloadComposer(dst string) error {
	client := &http.Client{Timeout: 120 * time.Second}
	req, err := http.NewRequest(http.MethodGet, composerURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %s", resp.Status)
	}
	tmp := dst + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != strings.TrimPrefix(composerSHA256, "sha256:") {
		_ = os.Remove(tmp)
		return fmt.Errorf("sha256 mismatch during download")
	}
	return os.Rename(tmp, dst)
}
