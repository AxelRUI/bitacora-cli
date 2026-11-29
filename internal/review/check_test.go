package review_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/proposal"
	"github.com/mothylag/bitacora-cli/internal/review"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

// fake records the items it is asked about and answers with findings.
type fake struct {
	items    []review.Item
	findings []review.Finding
	err      error
}

func (f *fake) Name() string { return "fake" }
func (f *fake) Review(_ context.Context, items []review.Item) ([]review.Finding, error) {
	f.items = items
	return f.findings, f.err
}

func check(t *testing.T, p *testpkg.Package, opts review.Options) *review.Report {
	t.Helper()
	cfg, err := bitpkg.LoadConfig(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := bitpkg.LoadSettings(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := review.Check(context.Background(), p.Root, cfg, s, p.Repo, opts)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

var restEntry = testpkg.Entry{ID: "tech-rest", Section: "decisiones-tecnicas", Layer: "publica", Extra: "tags: [grpc, rest]\n",
	Body: "# La comunicación interna usa REST\n\nLos servicios internos se comunican por REST."}

func TestCheckClean(t *testing.T) {
	p := testpkg.New(t)
	f := &fake{}
	rep := check(t, p, review.Options{Reviewer: f})
	if !rep.OK() || rep.Entries != 4 || len(rep.Changed) != 0 || len(rep.Warnings) != 0 || rep.Version != "1.0.0" {
		t.Fatalf("report %+v", rep)
	}
	if f.items != nil {
		t.Fatal("reviewer called with nothing changed")
	}
}

func TestCheckReviewsChangedEntries(t *testing.T) {
	p := testpkg.New(t)
	p.Write(restEntry)
	f := &fake{findings: []review.Finding{
		{Kind: review.Contradiction, Entry: "tech-rest", Related: "arch-pub", Explanation: "REST contra gRPC", Confidence: review.High, Suggestion: "reemplazar"},
		{Kind: review.Duplicate, Entry: "tech-rest", Related: "arch-pub", Explanation: "x", Confidence: review.Low, Suggestion: "y"},
	}}
	rep := check(t, p, review.Options{Reviewer: f})
	if len(rep.Changed) != 1 || rep.Changed[0].ID != "tech-rest" {
		t.Fatalf("changed %+v", rep.Changed)
	}
	// Related across sections; the superseded tech-old is not a candidate.
	rel := []string{}
	for _, r := range f.items[0].Related {
		rel = append(rel, r.ID)
	}
	got := strings.Join(rel, ",")
	if !strings.Contains(got, "arch-pub") || strings.Contains(got, "tech-old") || strings.Contains(got, "tech-rest") {
		t.Fatalf("related %q", got)
	}
	if rep.Reviewer != "fake" || len(rep.Findings) != 1 || rep.Hidden != 1 {
		t.Fatalf("findings %+v hidden %d", rep.Findings, rep.Hidden)
	}

	// A modified entry counts as changed too; an edit that leaves it equal does not.
	p.Write(testpkg.Entry{ID: "bus-int", Section: "logica-negocio", Layer: "interna", Extra: "tags: [cobro]\n",
		Body: "# El cobro se reintenta cinco veces\n\nLos reintentos usan backoff exponencial."})
	if rep := check(t, p, review.Options{}); len(rep.Changed) != 2 {
		t.Fatalf("changed after edit: %d", len(rep.Changed))
	}
}

func TestCheckSkipsReview(t *testing.T) {
	p := testpkg.New(t)
	p.Write(restEntry)
	rep := check(t, p, review.Options{SkipReason: "omitida (--local)"})
	if rep.Skipped != "omitida (--local)" || len(rep.Items) != 1 {
		t.Fatalf("report %+v", rep)
	}
	// A failing reviewer does not fail the check: it is reported as skipped.
	rep = check(t, p, review.Options{Reviewer: &fake{err: errors.New("sin red")}})
	if rep.Skipped != "sin red" || !rep.OK() {
		t.Fatalf("report %+v", rep)
	}
}

func TestCheckProblemsAndWarnings(t *testing.T) {
	p := testpkg.New(t)
	// tech-new replaces tech-old; make tech-old active again.
	p.Write(testpkg.Entry{ID: "tech-old", Section: "decisiones-tecnicas", Layer: "publica", Body: "# Los servicios usan REST\n"})
	// A superseded entry nobody replaces, and one with the template title.
	p.Write(testpkg.Entry{ID: "arch-orphan", Section: "arquitectura", Layer: "publica", Status: bitpkg.StatusSuperseded, Body: "# Huérfana\n"})
	p.Write(testpkg.Entry{ID: "arch-tpl", Section: "arquitectura", Layer: "publica", Body: "# " + bitpkg.NewEntryTitle + "\n"})
	bad := filepath.Join(bitpkg.PackagePath(p.Root), "context", "arquitectura", "arch-bad.md")
	if err := os.WriteFile(bad, []byte("---\nid: otra\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := check(t, p, review.Options{})
	if rep.OK() || len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].Path, "arch-bad.md") {
		t.Fatalf("problems %+v", rep.Problems)
	}
	all := strings.Join(rep.Warnings, "\n")
	for _, want := range []string{"tech-new reemplaza a tech-old, pero tech-old sigue vigente", "arch-orphan está reemplazada", "arch-tpl conserva el título"} {
		if !strings.Contains(all, want) {
			t.Fatalf("warnings lack %q:\n%s", want, all)
		}
	}
}

// An unsynced proposal is still compared with entries published since its base.
func TestCheckComparesWithNewerVersion(t *testing.T) {
	p := testpkg.New(t)
	w, err := proposal.Open(p.Root, p.Store)
	if err != nil {
		t.Fatal(err)
	}
	p.Write(restEntry)
	first, err := w.Propose("rest")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Repo.Switch(proposal.MainBranch); err != nil {
		t.Fatal(err)
	}
	p.Write(testpkg.Entry{ID: "arch-mesh", Section: "arquitectura", Layer: "publica", Extra: "tags: [grpc, rest]\n",
		Body: "# La comunicación interna pasa por la malla de servicios\n\nREST y gRPC pasan por la malla."})
	if _, err := w.Propose("malla"); err != nil {
		t.Fatal(err)
	}
	prop, _ := w.Pick("")
	if _, err := w.Approve(prop); err != nil {
		t.Fatal(err)
	}
	if err := w.Repo.Switch(first.Proposal.Branch); err != nil {
		t.Fatal(err)
	}

	f := &fake{}
	rep := check(t, p, review.Options{Reviewer: f})
	if rep.Version != "1.1.0" || len(f.items) != 1 {
		t.Fatalf("report %+v", rep)
	}
	found := false
	for _, r := range f.items[0].Related {
		found = found || r.ID == "arch-mesh"
	}
	if !found {
		t.Fatal("entry published after the proposal's base was not compared")
	}
}
