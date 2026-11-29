package query

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/store"
)

type fixture struct {
	t     *testing.T
	root  string
	repo  *git.Repo
	store *store.Store
	svc   *Service
}

func setup(t *testing.T) *fixture {
	t.Helper()
	if git.Available() != nil {
		t.Skip("git not available")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	root := t.TempDir()
	if _, err := bitpkg.Init(root, "pagos"); err != nil {
		t.Fatal(err)
	}
	repo, err := git.Open(bitpkg.PackagePath(root))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(bitpkg.StatePath(root), store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	svc, err := NewService(root, st)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, root: root, repo: repo, store: st, svc: svc}
}

type entrySpec struct {
	id, section, layer, status, extra, body string
}

func (f *fixture) write(e entrySpec) {
	f.t.Helper()
	if e.status == "" {
		e.status = bitpkg.StatusActive
	}
	content := fmt.Sprintf("---\nid: %s\nsection: %s\nstatus: %s\nlayer: %s\nauthor: test\n%s---\n%s\n",
		e.id, e.section, e.status, e.layer, e.extra, e.body)
	path := filepath.Join(bitpkg.PackagePath(f.root), "context", e.section, e.id+".md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) commit(tag string) {
	f.t.Helper()
	if err := f.repo.Add("."); err != nil {
		f.t.Fatal(err)
	}
	if err := f.repo.Commit("test"); err != nil {
		f.t.Fatal(err)
	}
	if tag != "" {
		if _, err := f.repo.Run("tag", tag); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) baseEntries() {
	f.write(entrySpec{id: "arch-pub", section: "arquitectura", layer: "publica", extra: "tags: [grpc]\ncritical: true\n",
		body: "# La comunicación interna usa gRPC\n\nMotivo: latencia y contratos tipados."})
	f.write(entrySpec{id: "bus-int", section: "logica-negocio", layer: "interna", extra: "tags: [cobro]\n",
		body: "# El cobro se reintenta tres veces\n\nLos reintentos usan backoff exponencial."})
	f.write(entrySpec{id: "tech-old", section: "decisiones-tecnicas", layer: "publica", status: bitpkg.StatusSuperseded,
		body: "# Los servicios usan REST\n\nDecisión anterior."})
	f.write(entrySpec{id: "tech-new", section: "decisiones-tecnicas", layer: "publica", extra: "supersedes: [tech-old]\n",
		body: "# Los servicios nuevos usan gRPC\n\nReemplaza a REST."})
}

func consumer(layers ...string) Principal { return Principal{Consumer: "tok1", Layers: layers} }

func TestSessionPinsVersion(t *testing.T) {
	f := setup(t)
	f.baseEntries()
	f.commit("v1.0.0")
	p := consumer("publica")

	info, err := f.svc.CreateSession(p, "^1")
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "1.0.0" {
		t.Fatalf("version = %q", info.Version)
	}

	// A new version published during the session must not leak into it.
	f.write(entrySpec{id: "arch-pub", section: "arquitectura", layer: "publica", body: "# Cambiado en 1.1"})
	f.commit("v1.1.0")

	e, err := f.svc.Entry(p, info.SessionID, "arch-pub")
	if err != nil {
		t.Fatal(err)
	}
	if e.Entry.Title != "La comunicación interna usa gRPC" || e.Version != "1.0.0" {
		t.Fatalf("session saw a newer version: %+v", e.Entry)
	}
	info2, err := f.svc.CreateSession(p, "")
	if err != nil || info2.Version != "1.1.0" {
		t.Fatalf("latest = %+v, %v", info2, err)
	}
	if _, err := f.svc.CreateSession(p, "^2"); !errors.Is(err, ErrNoVersion) {
		t.Fatalf("want ErrNoVersion, got %v", err)
	}
	if _, err := f.svc.CreateSession(p, ">=1"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("want ErrBadRequest, got %v", err)
	}
}

func TestUnpublishedFallsBackToMain(t *testing.T) {
	f := setup(t)
	f.baseEntries()
	f.commit("")
	info, err := f.svc.CreateSession(LocalPrincipal(), "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != UnpublishedVersion {
		t.Fatalf("version = %q", info.Version)
	}
	// Uncommitted edits are never served.
	f.write(entrySpec{id: "arch-pub", section: "arquitectura", layer: "publica", body: "# Sin commitear"})
	e, err := f.svc.Entry(LocalPrincipal(), info.SessionID, "arch-pub")
	if err != nil || e.Entry.Title == "Sin commitear" {
		t.Fatalf("served working tree: %+v, %v", e, err)
	}
}

func TestLayerFiltering(t *testing.T) {
	f := setup(t)
	f.baseEntries()
	f.commit("v1.0.0")
	p := consumer("publica")
	info, err := f.svc.CreateSession(p, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range info.Index.Sections {
		for _, e := range s.Entries {
			if e.ID == "bus-int" {
				t.Fatal("index leaked an internal entry")
			}
			if e.ID == "tech-old" {
				t.Fatal("index lists a superseded entry")
			}
		}
	}
	if len(info.Index.Critical) != 1 || info.Index.Critical[0].ID != "arch-pub" {
		t.Fatalf("critical = %+v", info.Index.Critical)
	}
	if _, err := f.svc.Entry(p, info.SessionID, "bus-int"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("internal entry readable: %v", err)
	}
	sec, err := f.svc.Section(p, info.SessionID, "logica-negocio")
	if err != nil || len(sec.Entries) != 0 {
		t.Fatalf("section leaked: %+v, %v", sec, err)
	}
	res, err := f.svc.Search(p, info.SessionID, SearchRequest{Query: "cobro reintenta"})
	if err != nil || len(res.Hits) != 0 {
		t.Fatalf("search leaked: %+v, %v", res, err)
	}
	// The owner sees everything.
	local, err := f.svc.CreateSession(LocalPrincipal(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Entry(LocalPrincipal(), local.SessionID, "bus-int"); err != nil {
		t.Fatal(err)
	}
}

func TestSessionBelongsToConsumer(t *testing.T) {
	f := setup(t)
	f.baseEntries()
	f.commit("")
	info, err := f.svc.CreateSession(consumer("publica"), "")
	if err != nil {
		t.Fatal(err)
	}
	other := Principal{Consumer: "tok2", Layers: []string{"publica", "socios", "interna"}}
	if _, err := f.svc.Index(other, info.SessionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another consumer used the session: %v", err)
	}
}

func TestSearchAndSupersede(t *testing.T) {
	f := setup(t)
	f.baseEntries()
	f.commit("")
	p := LocalPrincipal()
	info, err := f.svc.CreateSession(p, "")
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.svc.Search(p, info.SessionID, SearchRequest{Query: "GRPC comunicacion"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) == 0 || res.Hits[0].ID != "arch-pub" {
		t.Fatalf("hits = %+v", res.Hits)
	}
	for _, h := range res.Hits {
		if h.ID == "tech-old" {
			t.Fatal("inactive entry in default search")
		}
	}
	res, err = f.svc.Search(p, info.SessionID, SearchRequest{Query: "REST", IncludeInactive: true, Section: "decisiones-tecnicas"})
	if err != nil || len(res.Hits) != 2 || res.Hits[0].ID != "tech-old" {
		t.Fatalf("inactive search = %+v, %v", res, err)
	}
	if _, err := f.svc.Search(p, info.SessionID, SearchRequest{Query: " ? "}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("empty query: %v", err)
	}
	old, err := f.svc.Entry(p, info.SessionID, "tech-old")
	if err != nil || len(old.SupersededBy) != 1 || old.SupersededBy[0] != "tech-new" {
		t.Fatalf("superseded_by = %+v, %v", old, err)
	}
}

func TestInvalidEntriesAreSkipped(t *testing.T) {
	f := setup(t)
	f.baseEntries()
	f.write(entrySpec{id: "arch-bad", section: "arquitectura", layer: "secreta", body: "# Capa inválida"})
	f.commit("")
	var warned []string
	f.svc.OnWarnings = func(_ string, w []string) { warned = w }
	info, err := f.svc.CreateSession(LocalPrincipal(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "arch-bad") {
		t.Fatalf("warnings = %v", warned)
	}
	if _, err := f.svc.Entry(LocalPrincipal(), info.SessionID, "arch-bad"); !errors.Is(err, ErrNotFound) {
		t.Fatal("invalid entry served")
	}
}

func TestAuditReconstructsSession(t *testing.T) {
	f := setup(t)
	f.baseEntries()
	f.commit("v1.0.0")
	p := consumer("publica")
	info, err := f.svc.CreateSession(p, "")
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Entry(p, info.SessionID, "arch-pub")
	f.svc.Entry(p, info.SessionID, "bus-int") // not visible: recorded as a miss
	f.svc.Search(p, info.SessionID, SearchRequest{Query: "gRPC"})

	sess, err := f.store.GetSession(info.SessionID)
	if err != nil || sess.Version != "1.0.0" || sess.Commit != info.Commit {
		t.Fatalf("session = %+v, %v", sess, err)
	}
	evs, err := f.store.SessionAudit(info.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, ev := range evs {
		ops = append(ops, ev.Op+":"+ev.Target+":"+strings.Join(ev.Results, ","))
	}
	got := strings.Join(ops, " | ")
	want := "index::tech-new,arch-pub | entry:arch-pub:arch-pub | entry:bus-int: | search:gRPC:arch-pub,tech-new"
	if got != want {
		t.Fatalf("audit:\n got %s\nwant %s", got, want)
	}
}
