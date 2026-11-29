// Package git is the only Bitácora layer that talks to git.
//
// It shells out to the `git` binary installed on the system. No other package
// should run git directly: `bita` commands (init, sync, status, diff, propose,
// ...) reuse Repo and add here the methods they need.
//
// Bitácora keeps its package in its own repository, independent from the
// project's code repository, even when .bitacora/ lives inside the project's
// working tree. To guarantee that, a package Repo always passes --git-dir and
// --work-tree explicitly and strips the GIT_* variables that would redirect
// git elsewhere, so git never discovers (or writes to) an enclosing repo.
package git

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var (
	// ErrGitNotFound means the git binary is not on the PATH.
	ErrGitNotFound = errors.New("git no está instalado o no está en el PATH")
	// ErrNotRepo means the directory is not a git repository.
	ErrNotRepo = errors.New("el directorio no es un repositorio git")
	// ErrNoIdentity means git has no author identity configured for commits.
	ErrNoIdentity = errors.New("git no tiene identidad configurada; ejecuta:\n" +
		"  git config --global user.name \"Tu Nombre\"\n" +
		"  git config --global user.email \"tu@correo.com\"")
)

// Available checks that the git binary is available.
func Available() error {
	if _, err := exec.LookPath("git"); err != nil {
		return ErrGitNotFound
	}
	return nil
}

// Repo is a git repository that commands run against.
type Repo struct {
	// dir is the directory git runs from (the work tree root for a package repo).
	dir string
	// gitDir, when set, pins the repository: git gets --git-dir/--work-tree and
	// never searches parent directories. Empty means normal git discovery.
	gitDir string
}

// Dir returns the directory git commands run from.
func (r *Repo) Dir() string { return r.dir }

// Open opens the repository whose work tree root is exactly dir, with its
// git directory at dir/.git. It never falls back to an enclosing repository:
// if dir/.git does not exist it returns ErrNotRepo, even when dir is inside
// another repo (e.g. the project's).
func Open(dir string) (*Repo, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	gitDir := filepath.Join(dir, ".git")
	if fi, err := os.Stat(gitDir); err != nil || !fi.IsDir() {
		return nil, ErrNotRepo
	}
	r := &Repo{dir: dir, gitDir: gitDir}
	if _, err := r.Run("rev-parse", "--git-dir"); err != nil {
		return nil, ErrNotRepo
	}
	return r, nil
}

// Init creates a new, independent repository at dir (git directory dir/.git)
// with "main" as the initial branch, even when dir is inside another repo.
func Init(dir string) (*Repo, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	boot := &Repo{dir: dir}
	if _, err := boot.Run("init", "--quiet", "--initial-branch=main", dir); err != nil {
		return nil, err
	}
	return Open(dir)
}

// Discover opens, read-only in spirit, the repository that contains dir using
// git's normal discovery (it may be an enclosing repo). It is meant to inspect
// the project's code repo, never to write to it. Returns ErrNotRepo if dir is
// not inside any repository.
func Discover(dir string) (*Repo, error) {
	r := &Repo{dir: dir}
	out, err := r.Run("rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(out) != "true" {
		return nil, ErrNotRepo
	}
	return r, nil
}

// redirectVars are environment variables that change which repository, index
// or object store git uses. They are removed for every command so a value
// inherited from the caller (e.g. bita run from a project's git hook) cannot
// point Bitácora at another repo.
var redirectVars = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_INDEX_FILE":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_COMMON_DIR":                   true,
	"GIT_NAMESPACE":                    true,
	"GIT_PREFIX":                       true,
	"GIT_CEILING_DIRECTORIES":          true,
	"GIT_DISCOVERY_ACROSS_FILESYSTEM":  true,
}

func cleanEnv() []string {
	env := os.Environ()
	out := env[:0:0]
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !redirectVars[name] {
			out = append(out, kv)
		}
	}
	return out
}

// Run executes `git <args...>` in the repo directory and returns stdout.
// If git fails, the error includes stderr.
func (r *Repo) Run(args ...string) (string, error) {
	return r.run(nil, nil, args...)
}

// run executes git with extra environment variables (applied after the
// redirect variables are stripped, so they may set GIT_INDEX_FILE) and stdin.
func (r *Repo) run(env []string, stdin []byte, args ...string) (string, error) {
	full := args
	if r.gitDir != "" {
		full = append([]string{"--git-dir=" + r.gitDir, "--work-tree=" + r.dir}, args...)
	}
	cmd := exec.Command("git", full...)
	cmd.Dir = r.dir
	cmd.Env = append(cleanEnv(), env...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), &CommandError{Args: args, Stderr: strings.TrimSpace(stderr.String()), Err: err}
	}
	return stdout.String(), nil
}

// CommandError describes a git command that exited with an error.
type CommandError struct {
	Args   []string
	Stderr string
	Err    error
}

func (e *CommandError) Error() string {
	msg := fmt.Sprintf("git %s: %v", strings.Join(e.Args, " "), e.Err)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

func (e *CommandError) Unwrap() error { return e.Err }

// ExitCode returns git's exit code, or -1 if it did not exit normally.
func (e *CommandError) ExitCode() int {
	var exitErr *exec.ExitError
	if errors.As(e.Err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// Add stages the given paths.
func (r *Repo) Add(paths ...string) error {
	_, err := r.Run(append([]string{"add", "--"}, paths...)...)
	return err
}

// HasStagedChanges reports whether there are staged changes under the given
// paths. With no paths, it considers the whole repository.
func (r *Repo) HasStagedChanges(paths ...string) (bool, error) {
	_, err := r.Run(append([]string{"diff", "--cached", "--quiet", "--"}, paths...)...)
	if err == nil {
		return false, nil
	}
	var cmdErr *CommandError
	if errors.As(err, &cmdErr) && cmdErr.ExitCode() == 1 {
		return true, nil
	}
	return false, err
}

// Commit creates a commit with only the given paths, without including other
// changes the user may have staged.
func (r *Repo) Commit(msg string, paths ...string) error {
	args := append([]string{"commit", "--quiet", "-m", msg, "--"}, paths...)
	if _, err := r.Run(args...); err != nil {
		var cmdErr *CommandError
		if errors.As(err, &cmdErr) && isIdentityError(cmdErr.Stderr) {
			return ErrNoIdentity
		}
		return err
	}
	return nil
}

func isIdentityError(stderr string) bool {
	return strings.Contains(stderr, "Please tell me who you are") ||
		strings.Contains(stderr, "unable to auto-detect email address") ||
		strings.Contains(stderr, "empty ident name")
}

// Config returns the effective value of a git config key for this repo
// (local, global or system), or "" if it is not set.
func (r *Repo) Config(key string) (string, error) {
	out, err := r.Run("config", "--get", key)
	if err == nil {
		return strings.TrimSpace(out), nil
	}
	var cmdErr *CommandError
	if errors.As(err, &cmdErr) && cmdErr.ExitCode() == 1 {
		return "", nil
	}
	return "", err
}

// SetLocalConfig sets a key in this repo's own config (.git/config).
func (r *Repo) SetLocalConfig(key, value string) error {
	_, err := r.Run("config", "--local", key, value)
	return err
}

// Tracks reports whether the repo tracks any file under path.
func (r *Repo) Tracks(path string) (bool, error) {
	out, err := r.Run("ls-files", "-z", "--", path)
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// Ignores reports whether path is ignored by the repo's ignore rules
// (.gitignore, .git/info/exclude, core.excludesFile).
func (r *Repo) Ignores(path string) (bool, error) {
	_, err := r.Run("check-ignore", "-q", "--", path)
	if err == nil {
		return true, nil
	}
	var cmdErr *CommandError
	if errors.As(err, &cmdErr) && cmdErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

// ListFiles returns the tracked and untracked (non-ignored) files of the
// working tree, relative to the repo directory.
func (r *Repo) ListFiles() ([]string, error) {
	out, err := r.Run("ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// ErrUnknownRef means a ref or commit could not be resolved.
var ErrUnknownRef = errors.New("referencia git desconocida")

// ResolveCommit resolves ref (branch, tag or SHA) to the full SHA of the
// commit it points to. Returns ErrUnknownRef if it does not exist.
func (r *Repo) ResolveCommit(ref string) (string, error) {
	if strings.HasPrefix(ref, "-") {
		return "", ErrUnknownRef
	}
	out, err := r.Run("rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		var cmdErr *CommandError
		if errors.As(err, &cmdErr) && cmdErr.ExitCode() == 1 {
			return "", ErrUnknownRef
		}
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Tags returns the names of all tags in the repository.
func (r *Repo) Tags() ([]string, error) {
	out, err := r.Run("tag", "--list")
	if err != nil {
		return nil, err
	}
	var tags []string
	for _, t := range strings.Split(out, "\n") {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	return tags, nil
}

// ListTree returns the paths of the files under dir in commit sha,
// recursively, relative to the repo root. It reads git objects only, so the
// working tree and index are irrelevant.
func (r *Repo) ListTree(sha, dir string) ([]string, error) {
	out, err := r.Run("ls-tree", "-r", "-z", "--name-only", "--full-tree", sha, "--", dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// ShowFile returns the content of path (relative to the repo root) in commit
// sha.
func (r *Repo) ShowFile(sha, path string) ([]byte, error) {
	out, err := r.Run("show", sha+":"+path)
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

// --- proposals --------------------------------------------------------------

// isExit reports whether err is a git failure with the given exit code.
func isExit(err error, code int) bool {
	var cmdErr *CommandError
	return errors.As(err, &cmdErr) && cmdErr.ExitCode() == code
}

// mapIdentity turns git's "who are you" failure into ErrNoIdentity.
func mapIdentity(err error) error {
	var cmdErr *CommandError
	if errors.As(err, &cmdErr) && isIdentityError(cmdErr.Stderr) {
		return ErrNoIdentity
	}
	return err
}

// CurrentBranch returns the short name of the checked-out branch, or "" when
// HEAD is detached.
func (r *Repo) CurrentBranch() (string, error) {
	out, err := r.Run("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		if isExit(err, 1) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// FileStatus is one entry of `git status`: a path and its two-letter code
// (index, work tree), e.g. "??", " M", "A ".
type FileStatus struct {
	Code string
	Path string
}

// Status returns the changed and untracked (non-ignored) files of the work
// tree, listing every untracked file individually. Renames are reported as
// a deletion plus an addition.
func (r *Repo) Status() ([]FileStatus, error) {
	out, err := r.Run("status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return nil, err
	}
	var files []FileStatus
	for _, rec := range strings.Split(out, "\x00") {
		if len(rec) < 4 {
			continue
		}
		files = append(files, FileStatus{Code: rec[:2], Path: rec[3:]})
	}
	return files, nil
}

// SwitchNew creates branch name at HEAD and checks it out, keeping the work
// tree and index as they are.
func (r *Repo) SwitchNew(name string) error {
	_, err := r.Run("switch", "--quiet", "--create", name)
	return err
}

// Switch checks out an existing branch. It fails instead of overwriting
// local changes.
func (r *Repo) Switch(name string) error {
	_, err := r.Run("switch", "--quiet", name)
	return err
}

// DeleteBranch deletes a local branch even if it is not merged.
func (r *Repo) DeleteBranch(name string) error {
	_, err := r.Run("branch", "--quiet", "-D", name)
	return err
}

// BranchExists reports whether refs/heads/name exists.
func (r *Repo) BranchExists(name string) (bool, error) {
	_, err := r.ResolveCommit("refs/heads/" + name)
	if errors.Is(err, ErrUnknownRef) {
		return false, nil
	}
	return err == nil, err
}

// Change is a file that differs between two commits. Status is A (added),
// M (modified), D (deleted) or T (type changed).
type Change struct {
	Status string
	Path   string
}

// DiffNames lists the files that differ between commits from and to under
// the given paths, without rename detection.
func (r *Repo) DiffNames(from, to string, paths ...string) ([]Change, error) {
	args := append([]string{"diff", "--name-status", "--no-renames", "-z", from, to, "--"}, paths...)
	out, err := r.Run(args...)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	var changes []Change
	for i := 0; i+1 < len(parts); i += 2 {
		changes = append(changes, Change{Status: parts[i][:1], Path: parts[i+1]})
	}
	return changes, nil
}

// MergeBase returns the best common ancestor of commits a and b.
func (r *Repo) MergeBase(a, b string) (string, error) {
	out, err := r.Run("merge-base", a, b)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// MergeTree performs a three-way merge of commits ours and theirs without
// touching the work tree, index or any ref. It returns the merged tree, or
// the paths in conflict (and no tree) when the merge is not clean.
func (r *Repo) MergeTree(ours, theirs string) (tree string, conflicts []string, err error) {
	tree, conflicts, err = r.MergeTreeConflicted(ours, theirs)
	if len(conflicts) > 0 {
		tree = ""
	}
	return tree, conflicts, err
}

// MergeTreeConflicted is MergeTree but it also returns the tree when there
// are conflicts: conflicted files hold git's conflict markers (or the
// surviving side of a modify/delete conflict) and must be replaced before
// committing, e.g. with TreeWith.
func (r *Repo) MergeTreeConflicted(ours, theirs string) (tree string, conflicts []string, err error) {
	out, err := r.Run("merge-tree", "--write-tree", "--no-messages", "--name-only", "-z", ours, theirs)
	if err != nil && !isExit(err, 1) {
		return "", nil, err
	}
	parts := strings.Split(out, "\x00")
	tree = strings.TrimSpace(parts[0])
	if err == nil {
		return tree, nil, nil
	}
	seen := map[string]bool{}
	for _, p := range parts[1:] {
		if p != "" && !seen[p] {
			seen[p] = true
			conflicts = append(conflicts, p)
		}
	}
	return tree, conflicts, nil
}

// TreeWith returns a new tree: tree with the given files replaced (or added)
// with their content, or removed when the content is nil. It uses a
// temporary index, so the repo's index and work tree are untouched.
func (r *Repo) TreeWith(tree string, files map[string][]byte) (string, error) {
	f, err := os.CreateTemp(r.gitDir, "bita-index-*")
	if err != nil {
		return "", err
	}
	index := f.Name()
	f.Close()
	os.Remove(index) // git creates it; an empty file is not a valid index
	defer os.Remove(index)
	env := []string{"GIT_INDEX_FILE=" + index}
	if _, err := r.run(env, nil, "read-tree", tree); err != nil {
		return "", err
	}
	for path, content := range files {
		if content == nil {
			if _, err := r.run(env, nil, "update-index", "--force-remove", "--", path); err != nil {
				return "", err
			}
			continue
		}
		blob, err := r.run(nil, content, "hash-object", "-w", "--stdin")
		if err != nil {
			return "", err
		}
		info := "100644," + strings.TrimSpace(blob) + "," + path
		if _, err := r.run(env, nil, "update-index", "--add", "--cacheinfo", info); err != nil {
			return "", err
		}
	}
	out, err := r.run(env, nil, "write-tree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// MergeFile merges three versions of a file (nil = empty) and returns the
// result with diff3-style conflict markers labeled with the given names, and
// whether conflicts remain.
func MergeFile(ours, base, theirs []byte, oursLabel, baseLabel, theirsLabel string) ([]byte, bool, error) {
	dir, err := os.MkdirTemp("", "bita-merge-*")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(dir)
	names := []string{"ours", "base", "theirs"}
	for i, data := range [][]byte{ours, base, theirs} {
		if err := os.WriteFile(filepath.Join(dir, names[i]), data, 0o600); err != nil {
			return nil, false, err
		}
	}
	tmp := &Repo{dir: dir}
	out, err := tmp.Run("merge-file", "-p", "--diff3", "-L", oursLabel, "-L", baseLabel, "-L", theirsLabel, "ours", "base", "theirs")
	if err != nil {
		var cmdErr *CommandError
		// Exit code = number of conflicts (positive); negative/>127 is an error.
		if errors.As(err, &cmdErr) && cmdErr.ExitCode() > 0 && cmdErr.ExitCode() < 128 {
			return []byte(out), true, nil
		}
		return nil, false, err
	}
	return []byte(out), false, nil
}

// CommitTree creates a commit object for tree with the given parents and
// returns its SHA. No ref is updated.
func (r *Repo) CommitTree(tree, msg string, parents ...string) (string, error) {
	args := []string{"commit-tree", tree, "-m", msg}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	out, err := r.Run(args...)
	if err != nil {
		return "", mapIdentity(err)
	}
	return strings.TrimSpace(out), nil
}

// UpdateRef points ref at newSHA only if it currently points at oldSHA, so a
// concurrent change is never overwritten.
func (r *Repo) UpdateRef(ref, newSHA, oldSHA, reason string) error {
	_, err := r.Run("update-ref", "-m", reason, ref, newSHA, oldSHA)
	return err
}

// MergeFFOnly fast-forwards the checked-out branch to sha, updating the work
// tree. It fails (changing nothing) if that is not a fast-forward or would
// overwrite local changes.
func (r *Repo) MergeFFOnly(sha string) error {
	_, err := r.Run("merge", "--quiet", "--ff-only", sha)
	return err
}

// CreateTag creates an annotated tag name on commit sha. It fails if the tag
// already exists.
func (r *Repo) CreateTag(name, sha, msg string) error {
	_, err := r.Run("tag", "--annotate", "-m", msg, name, sha)
	return mapIdentity(err)
}

// TagsAt returns the tags that point at commit sha.
func (r *Repo) TagsAt(sha string) ([]string, error) {
	out, err := r.Run("tag", "--points-at", sha)
	if err != nil {
		return nil, err
	}
	var tags []string
	for _, t := range strings.Split(out, "\n") {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	return tags, nil
}

// AuthorEmail returns the email git would record as author of a commit made
// now (environment, then repo/global config), or ErrNoIdentity.
func (r *Repo) AuthorEmail() (string, error) {
	out, err := r.Run("var", "GIT_AUTHOR_IDENT")
	if err != nil {
		return "", mapIdentity(err)
	}
	start, end := strings.IndexByte(out, '<'), strings.IndexByte(out, '>')
	if start < 0 || end <= start+1 {
		return "", ErrNoIdentity
	}
	return out[start+1 : end], nil
}

// --- remotes ----------------------------------------------------------------

// Clone clones source (a URL or a local path) into dir, which must not exist
// or be empty, checking out branch. dir gets its own git directory (dir/.git)
// even when it sits inside another repo.
func Clone(source, dir, branch string) (*Repo, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, err
	}
	boot := &Repo{dir: filepath.Dir(dir)}
	if _, err := boot.Run("clone", "--quiet", "--origin", "origin", "--branch", branch, "--", source, dir); err != nil {
		return nil, err
	}
	return Open(dir)
}

// RemoteURL returns the URL of remote name, or "" if there is no such remote.
func (r *Repo) RemoteURL(name string) (string, error) {
	return r.Config("remote." + name + ".url")
}

// Fetch downloads branches and tags from remote. It fails, changing nothing
// for that ref, if a local tag would be overwritten.
func (r *Repo) Fetch(remote string) error {
	_, err := r.Run("fetch", "--quiet", "--tags", "--prune", remote)
	return err
}

// IsAncestor reports whether commit a is an ancestor of (or equal to) b.
func (r *Repo) IsAncestor(a, b string) (bool, error) {
	_, err := r.Run("merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	if isExit(err, 1) {
		return false, nil
	}
	return false, err
}
