package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/query"
)

func sampleIndex(n int) *query.Index {
	s := query.IndexSection{Name: "arquitectura"}
	for i := 0; i < n; i++ {
		s.Entries = append(s.Entries, query.IndexEntry{ID: "arch-" + string(rune('a'+i%26)), Title: strings.Repeat("título ", 5)})
	}
	return &query.Index{Package: "p", Version: "1.0.0", Critical: []query.IndexEntry{{ID: "crit-1", Title: "Regla crítica"}}, Sections: []query.IndexSection{s}}
}

func TestRenderCapsAndKeepsCritical(t *testing.T) {
	idx := sampleIndex(200)
	out := Render(idx, nil, 1500)
	if n := len([]rune(out)); n > 1500 {
		t.Fatalf("excede el tope: %d", n)
	}
	if !strings.Contains(out, "crit-1") || !strings.Contains(out, "Índice recortado") {
		t.Fatalf("falta la regla crítica o el aviso de recorte:\n%s", out)
	}
	if small := Render(sampleIndex(2), nil, 0); strings.Contains(small, "recortado") {
		t.Fatal("un índice pequeño no debe recortarse")
	}
}

func TestInstallIsIdempotentAndKeepsSettings(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".claude", "settings.json")
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(`{"model":"x"}`), 0o644)
	if changed, _, err := Install(root, Command); err != nil || !changed {
		t.Fatalf("primera instalación: changed=%v err=%v", changed, err)
	}
	if changed, _, err := Install(root, Command); err != nil || changed {
		t.Fatalf("segunda instalación debe ser no-op: changed=%v err=%v", changed, err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"model"`) || !strings.Contains(string(data), "hook session-start") {
		t.Fatalf("settings inesperado: %s", data)
	}
}

func TestRenderInlinesCriticalBodies(t *testing.T) {
	idx := sampleIndex(3)
	bodies := map[string]*query.EntryContent{"crit-1": {Entry: &bitpkg.Entry{
		ID: "crit-1", Section: "convenciones", Status: bitpkg.StatusActive, Title: "Regla crítica", Body: "# Regla crítica\nCUERPO-COMPLETO\n"}}}
	if out := Render(idx, bodies, 0); !strings.Contains(out, "CUERPO-COMPLETO") || strings.Count(out, "Regla crítica") < 1 {
		t.Fatalf("el cuerpo de la regla crítica debe ir completo:\n%s", out)
	}
	// Does not fit within 70% of a tiny budget: listed by title, body left out.
	if out := Render(idx, bodies, 400); strings.Contains(out, "CUERPO-COMPLETO") || !strings.Contains(out, "bitacora_read") {
		t.Fatalf("una regla que no cabe se lista solo por título:\n%s", out)
	}
}

func TestRenderGroupsByKeyword(t *testing.T) {
	idx := &query.Index{Package: "p", Version: "1.0.0", Sections: []query.IndexSection{{Name: "convenciones", Entries: []query.IndexEntry{
		{ID: "a", Title: "Uno", Tags: []string{"UI", "react"}},
		{ID: "b", Title: "Dos", Tags: []string{"ui"}},
		{ID: "c", Title: "Tres"},
	}}}}
	out := Render(idx, nil, 0)
	for _, want := range []string{"- ui (2): `a` Uno · `b` Dos", "- react (1)", "## Sin palabra clave", "`c` Tres (convenciones)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("falta %q en:\n%s", want, out)
		}
	}
}
