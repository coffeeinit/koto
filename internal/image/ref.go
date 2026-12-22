// Package image holds image records, image references, builds, push and pull,
// rootfs packing, the firecracker.yml reader, and the registry commands.
package image

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

var (
	repoRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*$`)
	tagRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
)

// ImageRef is a parsed name: [registry/]repo[:tag].
type ImageRef struct {
	Registry string // "" when the name has no registry host
	Repo     string // e.g. "web/nginx"
	Tag      string
}

func validRepoName(repo string) bool {
	if !repoRe.MatchString(repo) {
		return false
	}

	for _, part := range strings.Split(repo, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}

	return true
}

// ParseImageRef parses an image name. The default tag is latest.
func ParseImageRef(s string) (ImageRef, error) {
	if s == "" {
		return ImageRef{}, errs.Fail(errs.ExitUsage, "empty image name")
	}
	ref := ImageRef{Tag: "latest"}
	name := s
	// tag is after the last ":" only if it comes after the last "/"
	if i := strings.LastIndex(name, ":"); i >= 0 && i > strings.LastIndex(name, "/") {
		ref.Tag = name[i+1:]
		name = name[:i]
	}
	parts := strings.Split(name, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		ref.Registry = parts[0]
		parts = parts[1:]
	}
	ref.Repo = strings.Join(parts, "/")
	if ref.Repo == "" || ref.Tag == "" {
		return ImageRef{}, errs.Fail(errs.ExitUsage, "invalid image name %q (want repo/name:tag)", s)
	}
	if !validRepoName(ref.Repo) {
		return ImageRef{}, errs.Fail(errs.ExitUsage, "invalid image name %q: images are lowercase repo/name:tag", s)
	}
	if !tagRe.MatchString(ref.Tag) {
		return ImageRef{}, errs.Fail(errs.ExitUsage, "invalid image tag %q", ref.Tag)
	}
	if ref.Registry != "" {
		if ref.Registry == "." || ref.Registry == ".." ||
			strings.ContainsAny(ref.Registry, `/\?#@`) {
			return ImageRef{}, errs.Fail(errs.ExitUsage,
				"invalid image registry %q", ref.Registry)
		}
	}
	return ref, nil
}

// String returns the reference as text.
func (r ImageRef) String() string {
	if r.Registry != "" {
		return r.Registry + "/" + r.Repo + ":" + r.Tag
	}
	return r.Repo + ":" + r.Tag
}

// DirKey is the on-disk folder for the repo (registry host included, ":" safe).
func (r ImageRef) DirKey() string {
	reg := strings.ReplaceAll(r.Registry, ":", "+")
	if reg == "" {
		reg = "_"
	}
	return filepath.Join(reg, r.Repo)
}
