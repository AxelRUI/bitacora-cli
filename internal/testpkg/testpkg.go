// Package testpkg builds real Bitácora packages in temporary directories for
// tests of the consumption layers (api, mcpserver, cli). Only tests import it.
package testpkg

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/query"
	"github.com/mothylag/bitacora-cli/internal/store"
)

// Package is an initialized package with an open store and query service.
type Package struct {
	T     testing.TB
	Root  string
	Repo  *git.Repo
	Store *store.Store
	Svc   *query.Service
}

// IsolateGit skips the test when git is missing and gives git an isolated
// config and identity.
func IsolateGit(t testing.TB) {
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
}

// New initializes package "pagos" with Sample entries committed and tagged
// v1.0.0.
func New(t testing.TB) *Package {
	t.Helper()
	IsolateGit(t)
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
	svc, err := query.NewService(root, st)
	if err != nil {
		t.Fatal(err)
	}
	p := &Package{T: t, Root: root, Repo: repo, Store: st, Svc: svc}
	for _, e := range Sample {
		p.Write(e)
	}
	p.Commit("v1.0.0")
	return p
}

// Entry describes an entry file to write.
type Entry struct {
	ID, Section, Layer, Status, Extra, Body string
}

// Sample entries: one public critical rule, one internal business rule, and a
// public superseded/superseding pair.
var Sample = []Entry{
	{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Extra: "tags: [grpc]\ncritical: true\n",
		Body: "# La comunicación interna usa gRPC\n\nMotivo: latencia y contratos tipados."},
	{ID: "bus-int", Section: "logica-negocio", Layer: "interna", Extra: "tags: [cobro]\n",
		Body: "# El cobro se reintenta tres veces\n\nLos reintentos usan backoff exponencial."},
	{ID: "tech-old", Section: "decisiones-tecnicas", Layer: "publica", Status: bitpkg.StatusSuperseded,
		Body: "# Los servicios usan REST\n\nDecisión anterior."},
	{ID: "tech-new", Section: "decisiones-tecnicas", Layer: "publica", Extra: "supersedes: [tech-old]\n",
		Body: "# Los servicios nuevos usan gRPC\n\nReemplaza a REST."},
}

// Write writes an entry file in the working tree (not committed).
func (p *Package) Write(e Entry) {
	p.T.Helper()
	if e.Status == "" {
		e.Status = bitpkg.StatusActive
	}
	content := fmt.Sprintf("---\nid: %s\nsection: %s\nstatus: %s\nlayer: %s\nauthor: test\n%s---\n%s\n",
		e.ID, e.Section, e.Status, e.Layer, e.Extra, e.Body)
	path := filepath.Join(bitpkg.PackagePath(p.Root), "context", e.Section, e.ID+".md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		p.T.Fatal(err)
	}
}

// Commit commits everything and, if tag is not empty, tags the commit.
func (p *Package) Commit(tag string) {
	p.T.Helper()
	if err := p.Repo.Add("."); err != nil {
		p.T.Fatal(err)
	}
	if err := p.Repo.Commit("test"); err != nil {
		p.T.Fatal(err)
	}
	if tag != "" {
		if _, err := p.Repo.Run("tag", tag); err != nil {
			p.T.Fatal(err)
		}
	}
}
