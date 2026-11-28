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

func TestListFiles(t *testing.T) {
	setupGit(t)
	dir := t.TempDir()
	r, err := Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "tracked.go"), "package x\n")
	write(t, filepath.Join(dir, "sub", "untracked.go"), "package y\n")
	write(t, filepath.Join(dir, "ignored.log"), "x")
	write(t, filepath.Join(dir, ".gitignore"), "*.log\n")
	if err := r.Add("tracked.go"); err != nil {
		t.Fatal(err)
	}
	files, err := r.ListFiles()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(files, ",")
	for _, want := range []string{"tracked.go", "sub/untracked.go", ".gitignore"} {
		if !strings.Contains(got, want) {
			t.Fatalf("ListFiles %v missing %s", files, want)
		}
	}
	if strings.Contains(got, "ignored.log") {
		t.Fatalf("ListFiles %v includes ignored file", files)
	}
}

func TestOpenDoesNotFallBackToEnclosingRepo(t *testing.T) {
	setupGit(t)
	outer := t.TempDir()
	if _, err := Init(outer); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(outer, ".bitacora")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(inner); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("Open inside another repo: want ErrNotRepo, got %v", err)
	}
	// Discover, by contrast, finds the enclosing repo.
	if _, err := Discover(inner); err != nil {
		t.Fatalf("Discover: %v", err)
	}
}

func TestNestedRepoIsIndependent(t *testing.T) {
	setupGit(t)
	outer := t.TempDir()
	o, err := Init(outer)
	if err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(outer, ".bitacora")
	r, err := Init(inner)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inner, "a.md"), "x")
	if err := r.Add("."); err != nil {
		t.Fatal(err)
	}
	if err := r.Commit("msg"); err != nil {
		t.Fatal(err)
	}
	if staged, _ := o.HasStagedChanges(); staged {
		t.Fatal("outer repo index was modified")
	}
	if _, err := o.Run("rev-parse", "--verify", "-q", "HEAD"); err == nil {
		t.Fatal("outer repo got a commit")
	}
	if tracked, _ := o.Tracks(".bitacora"); tracked {
		t.Fatal("outer repo should not track .bitacora")
	}
}

func TestTracksAndIgnores(t *testing.T) {
	setupGit(t)
	dir := t.TempDir()
	r, err := Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "kept", "a.txt"), "x")
	write(t, filepath.Join(dir, "skip", "b.txt"), "x")
	write(t, filepath.Join(dir, ".git", "info", "exclude"), "/skip/\n")
	if err := r.Add("kept"); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Tracks("kept"); err != nil || !ok {
		t.Fatalf("Tracks(kept) = %v, %v", ok, err)
	}
	if ok, err := r.Tracks("skip"); err != nil || ok {
		t.Fatalf("Tracks(skip) = %v, %v", ok, err)
	}
	if ok, err := r.Ignores("skip/"); err != nil || !ok {
		t.Fatalf("Ignores(skip/) = %v, %v", ok, err)
	}
	if ok, err := r.Ignores("kept/"); err != nil || ok {
		t.Fatalf("Ignores(kept/) = %v, %v", ok, err)
	}
}

func TestSnapshotReads(t *testing.T) {
	setupGit(t)
	dir := t.TempDir()
	r, err := Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "ctx", "a", "one.md"), "v1")
	if err := r.Add("."); err != nil {
		t.Fatal(err)
	}
	if err := r.Commit("first"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run("tag", "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	first, err := r.ResolveCommit("v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	// A later commit and uncommitted edits must not affect reads at first.
	write(t, filepath.Join(dir, "ctx", "a", "one.md"), "v2")
	write(t, filepath.Join(dir, "ctx", "b", "two.md"), "x")
	if err := r.Add("."); err != nil {
		t.Fatal(err)
	}
	if err := r.Commit("second"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "ctx", "a", "one.md"), "dirty")

	files, err := r.ListTree(first, "ctx")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "ctx/a/one.md" {
		t.Fatalf("ListTree = %v", files)
	}
	data, err := r.ShowFile(first, "ctx/a/one.md")
	if err != nil || string(data) != "v1" {
		t.Fatalf("ShowFile = %q, %v", data, err)
	}
	tags, err := r.Tags()
	if err != nil || len(tags) != 1 || tags[0] != "v1.0.0" {
		t.Fatalf("Tags = %v, %v", tags, err)
	}
	if _, err := r.ResolveCommit("nope"); !errors.Is(err, ErrUnknownRef) {
		t.Fatalf("want ErrUnknownRef, got %v", err)
	}
	if _, err := r.ResolveCommit("--all"); !errors.Is(err, ErrUnknownRef) {
		t.Fatalf("want ErrUnknownRef for option-like ref, got %v", err)
	}
}
