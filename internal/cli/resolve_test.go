package cli

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

// conflictedClone returns a clone whose open proposal edits arch-pub while
// the origin published another edit of it (already brought by sync).
func conflictedClone(t *testing.T) string {
	t.Helper()
	origin := testpkg.New(t)
	dest := filepath.Join(t.TempDir(), "proyecto")
	if _, err := runClone(dest, bitpkg.PackagePath(origin.Root)); err != nil {
		t.Fatal(err)
	}
	pkg := &testpkg.Package{T: t, Root: dest}
	pkg.Write(testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Versión de la propuesta\n"})
	pkg.Write(testpkg.Entry{ID: "arch-side", Section: "arquitectura", Layer: "publica", Body: "# Otra\n"})
	if _, err := runPropose(dest, "edita arch-pub"); err != nil {
		t.Fatal(err)
	}
	origin.Write(testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Versión publicada\n"})
	origin.Commit("v1.0.1")
	if _, err := runSync(dest); !errors.Is(err, errSyncConflicts) {
		t.Fatalf("sync: %v", err)
	}
	return dest
}

func entryText(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(bitpkg.PackagePath(root), "context", "arquitectura", "arch-pub.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func ui(input string, interactive bool, edit func(string) error) (*resolveUI, *bytes.Buffer) {
	var out bytes.Buffer
	return &resolveUI{in: bufio.NewReader(strings.NewReader(input)), out: &out, interactive: interactive, edit: edit}, &out
}

func TestResolveWithKeep(t *testing.T) {
	dest := conflictedClone(t)
	u, _ := ui("", false, nil)

	if _, err := runResolve(dest, nil, u); err == nil || !strings.Contains(err.Error(), "--keep") {
		t.Fatalf("non-interactive without --keep: %v", err)
	}
	for _, bad := range [][]string{{"combinada"}, {"arch-zz=actual"}, {"arch-pub=otra"}} {
		if _, err := runResolve(dest, bad, u); err == nil {
			t.Fatalf("--keep %v accepted", bad)
		}
	}

	out, err := runResolve(dest, []string{"arch-pub=actual"}, u)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Conflictos resueltos", "versión 1.0.1", "arch-pub  actual", "arch-side", "bita approve prop-1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q lacks %q", out, want)
		}
	}
	if !strings.Contains(entryText(t, dest), "Versión publicada") {
		t.Fatal("current version not kept")
	}

	out, err = runResolve(dest, nil, u)
	if err != nil || !strings.Contains(out, "no hay conflictos") {
		t.Fatalf("rerun: %q %v", out, err)
	}
}

func TestResolveInteractiveCombine(t *testing.T) {
	dest := conflictedClone(t)
	edits := 0
	edit := func(path string) error {
		edits++
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if edits == 1 {
			return nil // leaves the markers: rejected, asked again
		}
		// Second try starts from the same text; keep the combined heading.
		text := string(data)
		start, end := strings.Index(text, "<<<<<<<"), strings.Index(text, ">>>>>>> versión actual\n")
		text = text[:start] + "# Versión combinada\n" + text[end+len(">>>>>>> versión actual\n"):]
		return os.WriteFile(path, []byte(text), 0o644)
	}
	u, out := ui("x\nc\nc\n", true, edit)
	res, err := runResolve(dest, nil, u)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	prompts := out.String()
	for _, want := range []string{"Conflicto 1/1: arch-pub (arquitectura)", "la modificaron", `"Versión de la propuesta"`, "<<<<<<< propuesta", "Responde p, a, c o q", "marcadores de conflicto", "✔ arch-pub: combinada"} {
		if !strings.Contains(prompts, want) {
			t.Fatalf("prompts lack %q:\n%s", want, prompts)
		}
	}
	if !strings.Contains(res, "arch-pub  combinada") || !strings.Contains(entryText(t, dest), "# Versión combinada") {
		t.Fatalf("result %q / entry %q", res, entryText(t, dest))
	}
}

func TestResolveInteractiveCancel(t *testing.T) {
	dest := conflictedClone(t)
	for _, input := range []string{"q\n", ""} { // explicit cancel, and EOF
		u, out := ui(input, true, nil)
		if _, err := runResolve(dest, nil, u); !errors.Is(err, errResolveCancelled) {
			t.Fatalf("input %q: %v\n%s", input, err, out)
		}
	}
	// Without an editor, combining is refused and the prompt repeats.
	u, out := ui("c\np\n", true, nil)
	res, err := runResolve(dest, nil, u)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No hay editor") || !strings.Contains(res, "arch-pub  propuesta") {
		t.Fatalf("prompts:\n%s\nresult: %s", out, res)
	}
	if !strings.Contains(entryText(t, dest), "Versión de la propuesta") {
		t.Fatal("proposal version not kept")
	}
}
