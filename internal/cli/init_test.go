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
	for _, want := range []string{`Paquete "pagos" inicializado`, ".bitacora/context", "arquitectura"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q does not contain %q", out, want)
		}
	}

	out, err = runInit(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "nada que hacer") {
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
