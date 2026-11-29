package bitpkg

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// originPackage creates a package with one entry, published as v1.0.0.
func originPackage(t *testing.T) string {
	t.Helper()
	dir, cfg, s := pkgWithConfig(t)
	if _, _, err := CreateEntry(dir, cfg, s, NewEntryOptions{Section: "arquitectura", Author: "a@b.c", Title: "Uno"}); err != nil {
		t.Fatal(err)
	}
	gitOut(t, pkgDir(dir), "add", ".")
	gitOut(t, pkgDir(dir), "commit", "-q", "-m", "entrada")
	gitOut(t, pkgDir(dir), "tag", "v1.0.0")
	return dir
}

func TestClone(t *testing.T) {
	origin := originPackage(t)
	dest := filepath.Join(t.TempDir(), "nuevo", "proyecto") // created by Clone
	res, err := Clone(dest, pkgDir(origin))
	if err != nil {
		t.Fatal(err)
	}
	if res.Config.Name != "pagos" || res.Latest != "1.0.0" || res.Entries != 1 || len(res.Problems) != 0 || res.CreatedSettings {
		t.Fatalf("result %+v", res)
	}
	if res.Project.Found {
		t.Fatal("no project repo expected")
	}
	if got := strings.TrimSpace(gitOut(t, pkgDir(dest), "branch", "--show-current")); got != "main" {
		t.Fatalf("branch %q", got)
	}
	if got := strings.TrimSpace(gitOut(t, pkgDir(dest), "status", "--porcelain")); got != "" {
		t.Fatalf("clone is dirty: %q", got)
	}
	// Local state is ignored.
	if err := os.MkdirAll(StatePath(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(StatePath(dest), "bita.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(gitOut(t, pkgDir(dest), "status", "--porcelain")); got != "" {
		t.Fatalf("state not ignored: %q", got)
	}

	if _, err := Clone(dest, pkgDir(origin)); !errors.Is(err, ErrAlreadyPackage) {
		t.Fatalf("second clone: %v", err)
	}
}

func TestCloneInsideProjectRepo(t *testing.T) {
	origin := originPackage(t)
	proj := newProject(t)
	res, err := Clone(proj, pkgDir(origin))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Project.Found || !res.Project.NeedsIgnore() {
		t.Fatalf("project %+v", res.Project)
	}
	if got := strings.TrimSpace(gitOut(t, proj, "diff", "--cached", "--name-only")); got != "main.go" {
		t.Fatalf("project repo index changed: %q", got)
	}
}

func TestCloneNotAPackage(t *testing.T) {
	setupGit(t)
	src := newDir(t, "plain")
	gitOut(t, src, "init", "-q", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(src, "README.md"), []byte("hola"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, src, "add", ".")
	gitOut(t, src, "commit", "-q", "-m", "x")

	dest := filepath.Join(t.TempDir(), "p")
	if _, err := Clone(dest, src); !errors.Is(err, ErrNotPackage) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("destination left behind: %v", err)
	}
	if _, err := Clone(t.TempDir(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing source accepted")
	}
	if _, err := Clone(t.TempDir(), "https://tok@example.com/x.git"); !errors.Is(err, ErrCredentialsInURL) {
		t.Fatalf("credentials: %v", err)
	}
}
