// Package git is the only Bitácora layer that talks to git.
//
// It shells out to the `git` binary installed on the system. No other package
// should run git directly: `bita` commands (init, sync, status, diff, propose,
// ...) reuse Repo and add here the methods they need.
package git

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

var (
	// ErrGitNotFound means the git binary is not on the PATH.
	ErrGitNotFound = errors.New("git no está instalado o no está en el PATH")
	// ErrNotRepo means the directory is not inside a git repository.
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
	dir string
}

// Dir returns the directory git commands run from.
func (r *Repo) Dir() string { return r.dir }

// Open opens the repository containing dir. It returns ErrNotRepo if dir is
// not inside a git repository.
func Open(dir string) (*Repo, error) {
	r := &Repo{dir: dir}
	out, err := r.Run("rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(out) != "true" {
		return nil, ErrNotRepo
	}
	return r, nil
}

// Init creates a new repository at dir with "main" as the initial branch.
func Init(dir string) (*Repo, error) {
	r := &Repo{dir: dir}
	if _, err := r.Run("init", "--initial-branch=main"); err != nil {
		return nil, err
	}
	return r, nil
}

// Run executes `git <args...>` in the repo directory and returns stdout.
// If git fails, the error includes stderr.
func (r *Repo) Run(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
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
