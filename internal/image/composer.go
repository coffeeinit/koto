package image

import (
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// php:8.3-cli-alpine ships PHP but NOT Composer, so the packer php
// provider provisions it into the builder rootfs from a pinned
// official composer.phar in the local blob cache, sha256-verified.
// Koto never downloads it: the user places it in the cache.
// Bump version+sha256 together from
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
	phar, err := cachedComposerPhar()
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

func cachedComposerPhar() (string, error) {
	dir := state.StatePath("blobs", "packer")
	dst := filepath.Join(dir, "composer-"+composerVersion+".phar")
	if sum, err := util.SHA256File(dst); err == nil && sum == composerSHA256 {
		return dst, nil
	}
	return "", errs.Fail(errs.ExitBuild, "composer %s phar not in local cache %s (koto never downloads toolchains); download it yourself from %s and place it there, or set KOTO_BUILDER_ROOTFS to a php rootfs that already has composer", composerVersion, dst, composerURL)
}
