package git

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setupGit skips the test when git is missing and sets an isolated identity and config.
func setupGit(t *testing.T) {
	t.Helper()
	if Available() != nil {
		t.Skip("git not available")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOpenNotRepo(t *testing.T) {
	setupGit(t)
	if _, err := Open(t.TempDir()); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("want ErrNotRepo, got %v", err)
	}
}

func TestInitAndOpen(t *testing.T) {
	setupGit(t)
	dir := t.TempDir()
	if _, err := Init(dir); err != nil {
		t.Fatal(err)
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Run("symbolic-ref", "--short", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "main" {
		t.Fatalf("initial branch %q, want main", out)
	}
}

func TestCommitOnlyGivenPaths(t *testing.T) {
	setupGit(t)
	dir := t.TempDir()
	r, err := Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "other.txt"), "user file")
	write(t, filepath.Join(dir, "mine", "a.txt"), "bita file")
	if err := r.Add("other.txt", "mine"); err != nil {
		t.Fatal(err)
	}

	staged, err := r.HasStagedChanges("mine")
	if err != nil || !staged {
		t.Fatalf("HasStagedChanges(mine) = %v, %v; want true", staged, err)
	}
	if err := r.Commit("msg", "mine"); err != nil {
		t.Fatal(err)
	}

	files, err := r.Run("show", "--name-only", "--format=", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(files, "other.txt") || !strings.Contains(files, "mine/a.txt") {
		t.Fatalf("commit contains %q", files)
	}
	if staged, _ := r.HasStagedChanges("mine"); staged {
		t.Fatal("nothing should remain staged under mine/")
	}
	if staged, _ := r.HasStagedChanges("other.txt"); !staged {
		t.Fatal("other.txt should still be staged")
	}
}
