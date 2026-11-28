package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunInit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	dir := filepath.Join(t.TempDir(), "pagos")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	out, err := runInit(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`Paquete "pagos" inicializado`, ".bitacora/context", "arquitectura", ".bitacora/AGENTS.md"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q does not contain %q", out, want)
		}
	}

	out, err = runInit(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "nada que hacer") || strings.Contains(out, "levantamiento") {
		t.Fatalf("output %q on rerun", out)
	}

	if err := os.RemoveAll(filepath.Join(dir, ".bitacora", "context", "convenciones")); err != nil {
		t.Fatal(err)
	}
	out, err = runInit(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "secciones creadas") || !strings.Contains(out, "convenciones") {
		t.Fatalf("output %q when restoring a section", out)
	}
}

func TestRunInitSuggestsBootstrap(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	dir := filepath.Join(t.TempDir(), "proyecto")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // also on rerun, while the context stays empty
		out, err := runInit(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "ya tiene código (1 archivo)") || !strings.Contains(out, "Lee .bitacora/AGENTS.md") {
			t.Fatalf("run %d: output %q does not suggest bootstrap", i, out)
		}
	}
}

func TestRunInitAdvisesIgnoringPackage(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	dir := filepath.Join(t.TempDir(), "proyecto")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	out, err := runInit(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"repositorio del paquete (.bitacora/.git)", "propio repositorio git", "/.bitacora/' >> .gitignore", ".git/info/exclude"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q does not contain %q", out, want)
		}
	}

	// Once ignored, the advice goes away.
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("/.bitacora/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err = runInit(dir, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "propio repositorio") {
		t.Fatalf("output %q still advises ignoring", out)
	}
}
