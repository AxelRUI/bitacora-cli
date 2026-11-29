package bitpkg

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var idRe = regexp.MustCompile(`^[a-z]+-[0-9A-HJKMNP-TV-Z]{26}$`)

func TestNewID(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	seen := map[string]bool{}
	for range 100 {
		id, err := NewID("arquitectura", now)
		if err != nil {
			t.Fatal(err)
		}
		if !idRe.MatchString(id) || !strings.HasPrefix(id, "arch-") {
			t.Fatalf("bad id %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
	// Time-ordered: a later timestamp sorts after.
	a, _ := NewID("convenciones", now)
	b, _ := NewID("convenciones", now.Add(time.Second))
	if a[:15] >= b[:15] {
		t.Fatalf("ids not time-ordered: %s >= %s", a, b)
	}
	if got := SectionPrefix("seguridad-datos"); got != "segu" {
		t.Fatalf("prefix of custom section = %q", got)
	}
}

// pkgWithConfig initializes a package and returns its root, config and settings.
func pkgWithConfig(t *testing.T) (string, *Config, *Settings) {
	t.Helper()
	setupGit(t)
	dir := newDir(t, "pagos")
	res := mustInit(t, dir, "")
	return dir, res.Config, res.Settings
}

func TestCreateEntry(t *testing.T) {
	dir, cfg, s := pkgWithConfig(t)
	id, path, err := CreateEntry(dir, cfg, s, NewEntryOptions{Section: "arquitectura", Author: "ana@empresa.com", Title: "Los servicios usan gRPC"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(id, "arch-") || path != filepath.Join(dir, ".bitacora", "context", "arquitectura", id+".md") {
		t.Fatalf("id %q path %q", id, path)
	}
	set, err := LoadEntries(dir, cfg, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Problems) > 0 {
		t.Fatalf("template is invalid: %v", set.Problems)
	}
	e := set.ByID[id]
	if e == nil || e.Layer != "interna" || e.Status != StatusActive || e.Author != "ana@empresa.com" || e.Title != "Los servicios usan gRPC" {
		t.Fatalf("entry %+v", e)
	}

	_, path, err = CreateEntry(dir, cfg, s, NewEntryOptions{Section: "convenciones", Author: "a@b.c", Layer: "publica"})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "layer: publica") || !strings.Contains(string(data), "# "+NewEntryTitle) {
		t.Fatalf("entry:\n%s", data)
	}
}

func TestCreateEntryErrors(t *testing.T) {
	dir, cfg, s := pkgWithConfig(t)
	if _, _, err := CreateEntry(dir, cfg, s, NewEntryOptions{Section: "nope", Author: "a@b.c"}); !errors.Is(err, ErrUnknownSection) {
		t.Fatalf("unknown section: %v", err)
	}
	if _, _, err := CreateEntry(dir, cfg, s, NewEntryOptions{Section: "arquitectura", Author: "a@b.c", Layer: "secreta"}); err == nil {
		t.Fatal("unknown layer accepted")
	}
	if _, _, err := CreateEntry(dir, cfg, s, NewEntryOptions{Section: "arquitectura", Author: "a@b.c", Title: "a\nb"}); err == nil {
		t.Fatal("multi-line title accepted")
	}
}

func writeEntry(t *testing.T, dir, section, id, front, body string) string {
	t.Helper()
	path := filepath.Join(dir, ".bitacora", "context", section, id+".md")
	content := "---\nid: " + id + "\nsection: " + section + "\n" + front + "---\n" + body
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSupersede(t *testing.T) {
	dir, cfg, s := pkgWithConfig(t)
	oldPath := writeEntry(t, dir, "decisiones-tecnicas", "tech-old",
		"status: active\nlayer: publica\n# keep this comment\ntags: [rest, http]\nauthor: ana\n",
		"# Los servicios usan REST\n\nCuerpo original.\n")
	newPath := writeEntry(t, dir, "arquitectura", "arch-new",
		"status: active\nlayer: publica\nsupersedes: tech-older\nauthor: ana\n",
		"# Los servicios usan gRPC\n")
	writeEntry(t, dir, "arquitectura", "tech-older", "status: superseded\nlayer: publica\nauthor: ana\n", "# x\n")

	res, err := Supersede(dir, cfg, s, "tech-old", "arch-new", "  Migramos a\ngRPC  ")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Old.Status != StatusSuperseded {
		t.Fatalf("result %+v", res)
	}
	if got := strings.Join(res.New.Supersedes, ","); got != "tech-older,tech-old" {
		t.Fatalf("supersedes = %q", got)
	}
	old, _ := os.ReadFile(oldPath)
	for _, want := range []string{"status: superseded", "# keep this comment", "tags: [rest, http]", "Cuerpo original.", "**Reemplazada por `arch-new`.** Migramos a gRPC"} {
		if !strings.Contains(string(old), want) {
			t.Fatalf("old entry lacks %q:\n%s", want, old)
		}
	}
	nw, _ := os.ReadFile(newPath)
	if !strings.Contains(string(nw), "supersedes: [tech-older, tech-old]") {
		t.Fatalf("new entry:\n%s", nw)
	}
	set, _ := LoadEntries(dir, cfg, s)
	if len(set.Problems) > 0 {
		t.Fatalf("problems after supersede: %v", set.Problems)
	}

	// Idempotent.
	res, err = Supersede(dir, cfg, s, "tech-old", "arch-new", "")
	if err != nil || res.Changed {
		t.Fatalf("second run: %+v %v", res, err)
	}
}

func TestSupersedeErrors(t *testing.T) {
	dir, cfg, s := pkgWithConfig(t)
	writeEntry(t, dir, "arquitectura", "arch-a", "status: active\nlayer: publica\nauthor: x\n", "# A\n")
	writeEntry(t, dir, "arquitectura", "arch-b", "status: active\nlayer: publica\nsupersedes: [arch-d]\nauthor: x\n", "# B\n")
	writeEntry(t, dir, "arquitectura", "arch-c", "status: obsolete\nlayer: publica\nauthor: x\n", "# C\n")
	writeEntry(t, dir, "arquitectura", "arch-d", "status: superseded\nlayer: publica\nauthor: x\n", "# D\n")
	writeEntry(t, dir, "arquitectura", "arch-bad", "status: nope\nlayer: publica\nauthor: x\n", "# Bad\n")

	cases := []struct{ id, by, want string }{
		{"arch-a", "arch-a", "a sí misma"},
		{"arch-zz", "arch-a", "no existe la entrada arch-zz"},
		{"arch-a", "arch-zz", "no existe la entrada arch-zz"},
		{"arch-a", "arch-c", "no está vigente"},
		{"arch-c", "arch-a", "obsoleta"},
		{"arch-d", "arch-a", "ya está reemplazada por arch-b"},
		{"arch-bad", "arch-a", "es inválida"},
		{"arch-d", "arch-b", ""}, // already done: no error
	}
	for _, c := range cases {
		_, err := Supersede(dir, cfg, s, c.id, c.by, "")
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s by %s: %v", c.id, c.by, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s by %s: got %v, want %q", c.id, c.by, err, c.want)
		}
	}
	// Mutual replacement is rejected.
	writeEntry(t, dir, "arquitectura", "arch-e", "status: active\nlayer: publica\nsupersedes: [arch-f]\nauthor: x\n", "# E\n")
	writeEntry(t, dir, "arquitectura", "arch-f", "status: active\nlayer: publica\nauthor: x\n", "# F\n")
	if _, err := Supersede(dir, cfg, s, "arch-e", "arch-f", ""); err == nil || !strings.Contains(err.Error(), "mutuamente") {
		t.Fatalf("mutual: %v", err)
	}
}

func TestCheckSource(t *testing.T) {
	for _, ok := range []string{"git@github.com:org/ctx.git", "ssh://git@host/org/ctx.git", "https://host/org/ctx.git", "../ctx", "/srv/ctx"} {
		if err := checkSource(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"https://user:pass@host/ctx.git", "https://ghp_token@host/ctx.git", "ssh://u:p@host/x", "", "--upload-pack=x"} {
		if err := checkSource(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if got := RedactSource("ssh://git@host/x.git"); got != "ssh://host/x.git" {
		t.Errorf("redact = %q", got)
	}
}
