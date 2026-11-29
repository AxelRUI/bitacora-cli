package cli

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

var newIDRe = regexp.MustCompile(`Entrada (arch-[0-9A-Z]{26}) creada en (\S+)`)

func TestNewCommand(t *testing.T) {
	p := testpkg.New(t)
	t.Chdir(p.Root)
	out, err := execute("new", "arquitectura", "--no-edit", "--title", "Las colas usan NATS")
	if err != nil {
		t.Fatal(err)
	}
	m := newIDRe.FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, "capa interna") || strings.Contains(out, "editor") {
		t.Fatalf("output %q", out)
	}
	if m[2] != ".bitacora/context/arquitectura/"+m[1]+".md" {
		t.Fatalf("path %q", m[2])
	}
	data, err := os.ReadFile(filepath.Join(p.Root, m[2]))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "author: test@example.com") || !strings.Contains(string(data), "# Las colas usan NATS") {
		t.Fatalf("entry:\n%s", data)
	}

	// With an editor: it runs on the file and the entry is validated afterwards.
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "true")
	out, err = execute("new", "convenciones", "--layer", "publica")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "capa publica") || !strings.Contains(out, "título de la plantilla") {
		t.Fatalf("output %q", out)
	}

	if _, err := runNew(p.Root, "nope", "", ""); !errors.Is(err, bitpkg.ErrUnknownSection) {
		t.Fatalf("unknown section: %v", err)
	}
}

func TestCheckNewEntry(t *testing.T) {
	p := testpkg.New(t)
	res, err := runNew(p.Root, "arquitectura", "", "Título real")
	if err != nil {
		t.Fatal(err)
	}
	if got := checkNewEntry(p.Root, res); !strings.Contains(got, "Formato válido") {
		t.Fatalf("valid entry: %q", got)
	}
	if err := os.WriteFile(res.Path, []byte("---\nid: otro\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := checkNewEntry(p.Root, res); !strings.Contains(got, "no es válida") {
		t.Fatalf("invalid entry: %q", got)
	}
	os.Remove(res.Path)
	if got := checkNewEntry(p.Root, res); !strings.Contains(got, "ya no existe") {
		t.Fatalf("deleted entry: %q", got)
	}
}

func TestSupersedeCommand(t *testing.T) {
	p := testpkg.New(t)
	p.Write(testpkg.Entry{ID: "arch-grpc2", Section: "arquitectura", Layer: "publica", Body: "# gRPC con streaming\n"})
	out, err := runSupersede(p.Root, "arch-pub", "arch-grpc2", "Agregamos streaming")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"arch-pub reemplazada por arch-grpc2", "status: superseded", "supersedes: arch-pub", "bita propose"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q lacks %q", out, want)
		}
	}
	out, err = runSupersede(p.Root, "arch-pub", "arch-grpc2", "")
	if err != nil || !strings.Contains(out, "nada que hacer") {
		t.Fatalf("rerun: %q %v", out, err)
	}
	if _, err := runSupersede(p.Root, "nada", "arch-grpc2", ""); err == nil {
		t.Fatal("missing entry accepted")
	}
	if _, err := runSupersede(t.TempDir(), "a", "b", ""); err == nil || !strings.Contains(err.Error(), "bita init") {
		t.Fatalf("no package: %v", err)
	}

	// The change goes through propose as a major bump.
	out, err = runPropose(p.Root, "reemplaza arch-pub")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "incremento estimado: mayor") {
		t.Fatalf("propose output %q", out)
	}
}

func TestCloneAndSyncCommands(t *testing.T) {
	origin := testpkg.New(t)
	dest := filepath.Join(t.TempDir(), "proyecto")
	out, err := runClone(dest, bitpkg.PackagePath(origin.Root))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`Paquete "pagos" clonado`, "versión:   1.0.0", "entradas:  4", "bita sync"} {
		if !strings.Contains(out, want) {
			t.Fatalf("clone output %q lacks %q", out, want)
		}
	}
	if _, err := runClone(dest, bitpkg.PackagePath(origin.Root)); !errors.Is(err, bitpkg.ErrAlreadyPackage) {
		t.Fatalf("second clone: %v", err)
	}

	out, err = runSync(dest)
	if err != nil || !strings.Contains(out, "Ya tienes la versión actual") {
		t.Fatalf("sync: %q %v", out, err)
	}

	origin.Write(testpkg.Entry{ID: "conv-x", Section: "convenciones", Layer: "publica", Body: "# X\n"})
	origin.Commit("v1.1.0")
	out, err = runSync(dest)
	if err != nil || !strings.Contains(out, "Versión actual traída") || !strings.Contains(out, "conv-x") {
		t.Fatalf("sync after publish: %q %v", out, err)
	}

	// Conflicting proposal: output is printed and the command fails.
	pkg := &testpkg.Package{T: t, Root: dest}
	pkg.Write(testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Local\n"})
	if _, err := runPropose(dest, "edita"); err != nil {
		t.Fatal(err)
	}
	origin.Write(testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Origen\n"})
	origin.Commit("v1.1.1")
	out, err = runSync(dest)
	if !errors.Is(err, errSyncConflicts) || !strings.Contains(out, "conflictos estructurales") || !strings.Contains(out, "arch-pub") {
		t.Fatalf("conflict: %q %v", out, err)
	}

	out, err = runSync(origin.Root)
	if err != nil || !strings.Contains(out, "sin origen remoto") {
		t.Fatalf("local sync: %q %v", out, err)
	}
}
