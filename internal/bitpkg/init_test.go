package bitpkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

// newDir creates an empty directory with the given name.
func newDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitCount(t *testing.T, dir string) int {
	t.Helper()
	return len(strings.Split(gitOut(t, dir, "log", "--format=%H"), "\n"))
}

func mustInit(t *testing.T, dir, name string) *InitResult {
	t.Helper()
	res, err := Init(dir, name)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	return res
}

func TestInitEmptyDir(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	res := mustInit(t, dir, "")

	if !res.CreatedConfig || !res.CreatedSettings || !res.CreatedRepo || !res.Committed {
		t.Fatalf("unexpected result: %+v", res)
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "pagos" {
		t.Fatalf("name %q, want the directory name", cfg.Name)
	}
	for _, s := range DefaultSections {
		if _, err := os.Stat(filepath.Join(dir, ".bitacora", "context", s, ".gitkeep")); err != nil {
			t.Fatalf("missing section %s: %v", s, err)
		}
	}
	if commitCount(t, dir) != 1 {
		t.Fatal("want exactly one commit")
	}
	msg := gitOut(t, dir, "log", "-1", "--format=%B")
	if !strings.HasPrefix(msg, "init: paquete pagos") || !strings.Contains(msg, "Bita-Type: init") {
		t.Fatalf("unexpected commit message: %q", msg)
	}
	// Nothing outside .bitacora/.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != ".bitacora" && e.Name() != ".git" {
			t.Fatalf("unexpected file at root: %s", e.Name())
		}
	}
}

func TestInitIsIdempotent(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	mustInit(t, dir, "")
	res := mustInit(t, dir, "")
	if res.Changed() || !res.AlreadyInitialized() {
		t.Fatalf("second run should not change anything: %+v", res)
	}
	if commitCount(t, dir) != 1 {
		t.Fatal("want no new commits")
	}
	// Passing the same explicit name again is also valid.
	mustInit(t, dir, "pagos")
}

func TestInitRecreatesMissingSection(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	mustInit(t, dir, "")
	if err := os.RemoveAll(filepath.Join(dir, ".bitacora", "context", "convenciones")); err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "commit", "-qam", "remove convenciones")

	res := mustInit(t, dir, "")
	if len(res.CreatedSections) != 1 || res.CreatedSections[0] != "convenciones" || !res.Committed {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestInitCustomContextDir(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	if err := SaveSettings(dir, &Settings{ContextDir: "docs/ctx"}); err != nil {
		t.Fatal(err)
	}
	mustInit(t, dir, "")
	if _, err := os.Stat(filepath.Join(dir, ".bitacora", "docs", "ctx", "arquitectura")); err != nil {
		t.Fatalf("section not created in custom contextDir: %v", err)
	}
}

func TestInitInvalidContextDir(t *testing.T) {
	setupGit(t)
	for _, d := range []string{"../outside", "/abs", ".", ""} {
		t.Run(d, func(t *testing.T) {
			dir := newDir(t, "pagos")
			path := filepath.Join(dir, ".bitacora", "settings.json")
			_ = os.MkdirAll(filepath.Dir(path), 0o755)
			_ = os.WriteFile(path, []byte(`{"contextDir": "`+d+`"}`), 0o644)
			if _, err := Init(dir, ""); err == nil {
				t.Fatalf("want error for contextDir %q", d)
			}
		})
	}
}

func TestInitNames(t *testing.T) {
	setupGit(t)

	t.Run("differs from existing", func(t *testing.T) {
		dir := newDir(t, "pagos")
		mustInit(t, dir, "")
		if _, err := Init(dir, "otro"); err == nil {
			t.Fatal("want error on rename")
		}
	})
	t.Run("invalid explicit name", func(t *testing.T) {
		if _, err := Init(newDir(t, "pagos"), "Pagos X"); err == nil {
			t.Fatal("want error for invalid name")
		}
	})
	t.Run("invalid directory without name", func(t *testing.T) {
		if _, err := Init(newDir(t, "Mi Proyecto"), ""); err == nil {
			t.Fatal("want error for invalid directory name")
		}
	})
	t.Run("explicit name over invalid directory", func(t *testing.T) {
		res := mustInit(t, newDir(t, "Mi Proyecto"), "pagos")
		if res.Config.Name != "pagos" {
			t.Fatalf("name %q", res.Config.Name)
		}
	})
}

func TestInitInsideExistingProject(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "proyecto")
	gitOut(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "add", "main.go")

	res := mustInit(t, dir, "")
	if res.CreatedRepo {
		t.Fatal("should not create a new repo")
	}
	files := gitOut(t, dir, "show", "--name-only", "--format=", "HEAD")
	if strings.Contains(files, "main.go") {
		t.Fatalf("commit included project files: %s", files)
	}
	if st := gitOut(t, dir, "status", "--porcelain"); !strings.Contains(st, "A  main.go") {
		t.Fatalf("main.go should still be staged; status:\n%s", st)
	}
}
