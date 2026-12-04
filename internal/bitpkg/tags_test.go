package bitpkg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddTagsKeepsFileAndSkipsDuplicates(t *testing.T) {
	root := t.TempDir()
	cfg := NewConfig("t")
	s := DefaultSettings()
	dir := filepath.Join(s.ContextPath(root), "convenciones")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "conv-1.md")
	orig := "---\nid: conv-1\nsection: convenciones\nstatus: active\nlayer: interna\ntags: [ui]\nauthor: a@b.c\n---\n\n# Título\n\nTexto.\n"
	if err := os.WriteFile(file, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	added, err := AddTags(root, cfg, s, "conv-1", []string{"UI", "react", "react"})
	if err != nil || len(added) != 1 || added[0] != "react" {
		t.Fatalf("added = %v err = %v; quería solo react", added, err)
	}
	data, _ := os.ReadFile(file)
	text := string(data)
	if !strings.Contains(text, "react") || !strings.Contains(text, "# Título\n\nTexto.") {
		t.Fatalf("archivo inesperado:\n%s", text)
	}
	if added, err := AddTags(root, cfg, s, "conv-1", []string{"react"}); err != nil || len(added) != 0 {
		t.Fatalf("repetir no debe cambiar nada: %v %v", added, err)
	}
	if _, err := AddTags(root, cfg, s, "no-existe", []string{"x"}); err == nil {
		t.Fatal("una entrada inexistente debe fallar")
	}
}
