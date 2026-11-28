package bitpkg

import (
	"errors"
	"strings"
	"testing"
)

const sampleEntry = `---
id: arch-01JD8K
section: arquitectura
status: active
layer: interna
supersedes: tech-01J9X2
scope: [servicio-pagos, servicio-ordenes]
tags: [grpc]
author: ana
critical: true
---
# La comunicación interna usa gRPC

Motivo: latencia y contratos tipados.
`

func TestParseEntry(t *testing.T) {
	e, err := ParseEntry([]byte(sampleEntry))
	if err != nil {
		t.Fatal(err)
	}
	if e.ID != "arch-01JD8K" || e.Title != "La comunicación interna usa gRPC" || !e.Critical {
		t.Fatalf("unexpected entry: %+v", e)
	}
	if len(e.Supersedes) != 1 || e.Supersedes[0] != "tech-01J9X2" {
		t.Fatalf("scalar supersedes not accepted: %v", e.Supersedes)
	}
	if len(e.Scope) != 2 {
		t.Fatalf("scope = %v", e.Scope)
	}
	if !strings.HasPrefix(e.Body, "# La comunicación") {
		t.Fatalf("body = %q", e.Body)
	}
	if err := e.Validate(NewConfig("p"), "arquitectura", "arch-01JD8K.md"); err != nil {
		t.Fatal(err)
	}
}

func TestParseEntryErrors(t *testing.T) {
	if _, err := ParseEntry([]byte("# no frontmatter")); !errors.Is(err, ErrNoFrontmatter) {
		t.Fatalf("want ErrNoFrontmatter, got %v", err)
	}
	if _, err := ParseEntry([]byte("---\nid: x\n")); err == nil {
		t.Fatal("unclosed frontmatter should fail")
	}
}

func TestEntryValidate(t *testing.T) {
	cfg := NewConfig("p")
	base := func() *Entry {
		return &Entry{ID: "arch-1", Section: "arquitectura", Status: StatusActive, Layer: "interna", Author: "a"}
	}
	cases := map[string]func(e *Entry) (dir, file string){
		"file mismatch":   func(e *Entry) (string, string) { return "arquitectura", "other.md" },
		"dir mismatch":    func(e *Entry) (string, string) { return "convenciones", "arch-1.md" },
		"unknown status":  func(e *Entry) (string, string) { e.Status = "activa"; return "arquitectura", "arch-1.md" },
		"unknown layer":   func(e *Entry) (string, string) { e.Layer = "secreta"; return "arquitectura", "arch-1.md" },
		"missing author":  func(e *Entry) (string, string) { e.Author = ""; return "arquitectura", "arch-1.md" },
		"unknown section": func(e *Entry) (string, string) { e.Section = "otra"; return "otra", "arch-1.md" },
	}
	for name, mutate := range cases {
		e := base()
		dir, file := mutate(e)
		if err := e.Validate(cfg, dir, file); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
