package image

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// GitContextSpec represents a parsed remote Git/GitHub build or convert context URL.
// Supported forms:
//   - https://github.com/owner/repo
//   - https://github.com/owner/repo.git#main:subdir
//   - github.com/owner/repo#v1.0:services/api
//   - git@github.com:owner/repo.git#branch:subdir
type GitContextSpec struct {
	RepoURL     string
	Ref         string
	Subdir      string
	DefaultName string
}

// IsGitContext returns true if spec points to a GitHub/Git repository URL rather than a local filesystem path.
func IsGitContext(spec string) bool {
	_, ok := ParseGitContextSpec(spec)
	return ok
}

// ParseGitContextSpec parses GitHub / Git repository context specs with optional #ref and :subdir.
func ParseGitContextSpec(spec string) (GitContextSpec, bool) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return GitContextSpec{}, false
	}
	isGit := strings.HasPrefix(s, "https://") ||
		strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "git+https://") ||
		strings.HasPrefix(s, "git://") ||
		strings.HasPrefix(s, "ssh://") ||
		strings.HasPrefix(s, "git@") ||
		strings.HasPrefix(s, "github.com/") ||
		strings.HasPrefix(s, "gitlab.com/") ||
		strings.HasPrefix(s, "codeberg.org/") ||
		strings.HasPrefix(s, "bitbucket.org/")
	if !isGit {
		return GitContextSpec{}, false
	}

	s = strings.TrimPrefix(s, "git+")
	if strings.HasPrefix(s, "github.com/") || strings.HasPrefix(s, "gitlab.com/") ||
		strings.HasPrefix(s, "codeberg.org/") || strings.HasPrefix(s, "bitbucket.org/") {
		s = "https://" + s
	}

	var ref, subdir string
	// github.com/owner/repo@ref[#subdir] form.
	if !strings.HasPrefix(s, "git@") {
		base, frag, hasFrag := strings.Cut(s, "#")
		if at := strings.LastIndex(base, "@"); at > strings.LastIndex(base, "/") && at > 0 {
			ref = base[at+1:]
			s = base[:at]
			if hasFrag {
				subdir = strings.Trim(frag, "/")
			}
		}
	}
	if ref == "" {
		if left, frag, hasHash := strings.Cut(s, "#"); hasHash {
			s = left
			if r, sub, hasColon := strings.Cut(frag, ":"); hasColon {
				ref, subdir = r, sub
			} else {
				ref = frag
			}
		} else {
			// Check for :subdir when there is no #ref.
			if strings.HasPrefix(s, "git@") {
				// git@host:owner/repo.git[:subdir]
				if first := strings.IndexByte(s, ':'); first >= 0 {
					if second := strings.IndexByte(s[first+1:], ':'); second >= 0 {
						idx := first + 1 + second
						subdir = s[idx+1:]
						s = s[:idx]
					}
				}
			} else if schemeIdx := strings.Index(s, "://"); schemeIdx >= 0 {
				rest := s[schemeIdx+3:]
				if slashIdx := strings.IndexByte(rest, '/'); slashIdx >= 0 {
					afterHost := rest[slashIdx:]
					if colonIdx := strings.IndexByte(afterHost, ':'); colonIdx >= 0 {
						absColon := schemeIdx + 3 + slashIdx + colonIdx
						subdir = s[absColon+1:]
						s = s[:absColon]
					}
				}
			}
		}

	}
	subdir = strings.Trim(strings.TrimSpace(subdir), "/")
	repoClean := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(s), "/"), ".git")
	base := filepath.Base(repoClean)
	if base == "" || base == "." || base == "/" {
		base = "koto-image"
	}
	defaultName := strings.ToLower(base)
	return GitContextSpec{
		RepoURL:     strings.TrimSpace(s),
		Ref:         strings.TrimSpace(ref),
		Subdir:      subdir,
		DefaultName: defaultName,
	}, true
}

// ResolveGitContext shallow-clones a Git/GitHub repository context into KOTO_HOME/tmp
// and returns the resolved context directory, derived default image name, and a cleanup function.
func ResolveGitContext(spec string) (localDir string, defaultName string, cleanup func(), isGit bool, err error) {
	return resolveGitContext(spec, humanReporter("build"))
}

func resolveGitContext(spec string, rep *progressReporter) (localDir string, defaultName string, cleanup func(), isGit bool, err error) {
	parsed, ok := ParseGitContextSpec(spec)
	if !ok {
		return spec, "", func() {}, false, nil
	}
	gitBin := os.Getenv("KOTO_GIT_BIN")
	if gitBin == "" {
		gitBin, err = util.LookTool("git")
		if err != nil {
			return "", "", func() {}, true, errs.Fail(errs.ExitHost, "building from GitHub/git URL requires git installed: %v", err)
		}
	}
	if err := state.EnsureHome(); err != nil {
		return "", "", func() {}, true, err
	}
	cloneDir := state.StatePath("tmp", "gitctx-"+util.RandSuffix(8))
	cleanupFn := func() { _ = os.RemoveAll(cloneDir) }

	rep.stage("git-context", "progress", "fetching git context "+redactGitURL(parsed.RepoURL)+" ...")
	args := []string{"clone", "--depth", "1"}
	if parsed.Ref != "" {
		args = append(args, "--branch", parsed.Ref)
	}
	args = append(args, parsed.RepoURL, cloneDir)

	cmd := exec.Command(gitBin, args...)
	if out, cerr := cmd.CombinedOutput(); cerr != nil {
		// If --branch failed because Ref is a commit SHA, do a shallow fetch + checkout.
		if parsed.Ref != "" {
			_ = os.RemoveAll(cloneDir)
			if err := os.MkdirAll(cloneDir, 0o700); err == nil {
				initCmd := exec.Command(gitBin, "init", "-q", cloneDir)
				if initCmd.Run() == nil {
					_ = exec.Command(gitBin, "-C", cloneDir, "remote", "add", "origin", parsed.RepoURL).Run()
					fetchCmd := exec.Command(gitBin, "-C", cloneDir, "fetch", "--depth", "1", "origin", parsed.Ref)
					if fout, ferr := fetchCmd.CombinedOutput(); ferr == nil {
						if coErr := exec.Command(gitBin, "-C", cloneDir, "checkout", "-q", "FETCH_HEAD").Run(); coErr == nil {
							goto cloned
						}
					} else {
						cleanupFn()
						return "", "", func() {}, true, errs.Fail(errs.ExitBuild, "git fetch %s#%s: %v\n%s", redactGitURL(parsed.RepoURL), parsed.Ref, ferr, strings.TrimSpace(string(fout)))
					}
				}
			}
		}
		cleanupFn()
		return "", "", func() {}, true, errs.Fail(errs.ExitBuild, "git clone %s: %v\n%s", redactGitURL(parsed.RepoURL), cerr, strings.TrimSpace(string(out)))
	}

cloned:
	targetDir := cloneDir
	if parsed.Subdir != "" {
		targetDir = filepath.Clean(filepath.Join(cloneDir, parsed.Subdir))
		if !strings.HasPrefix(targetDir, filepath.Clean(cloneDir)+string(os.PathSeparator)) && targetDir != filepath.Clean(cloneDir) {
			cleanupFn()
			return "", "", func() {}, true, errs.Fail(errs.ExitUsage, "git context subdir %q escapes repository", parsed.Subdir)
		}
		if !util.FileExists(targetDir) {
			cleanupFn()
			return "", "", func() {}, true, errs.Fail(errs.ExitNotFound, "subdir %q not found in %s", parsed.Subdir, redactGitURL(parsed.RepoURL))
		}
	}
	return targetDir, parsed.DefaultName, cleanupFn, true, nil
}

// redactGitURL strips any userinfo (credentials) from a git URL so
// clone logs/errors never leak tokens. Credentials are never stored:
// the clone is shallow, in KOTO_HOME/tmp, and removed after build.
func redactGitURL(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			if slash := strings.Index(rest, "/"); slash < 0 || at < slash {
				return u[:i+3] + "***@" + rest[at+1:]
			}
		}
	}
	return u
}
