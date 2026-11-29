package proposal_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/proposal"
	"github.com/mothylag/bitacora-cli/internal/store"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

var (
	propVersion = testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Versión de la propuesta\n"}
	pubVersion  = testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Versión publicada\n"}
	sideEntry   = testpkg.Entry{ID: "arch-side", Section: "arquitectura", Layer: "publica", Body: "# Otra entrada\n"}
)

// conflicted returns a clone with an open proposal that edits arch-pub (and
// adds arch-side) while the origin published another edit of arch-pub;
// sync already brought main. editProp customizes the proposal's change.
func conflicted(t *testing.T, editProp func(p *testpkg.Package)) (*testpkg.Package, *proposal.Workspace, *store.Proposal) {
	t.Helper()
	origin, ow := setup(t)
	dest, w := cloned(t, origin)
	editProp(dest)
	dest.Write(sideEntry)
	pr, err := w.Propose("edita arch-pub")
	if err != nil {
		t.Fatal(err)
	}
	publish(t, origin, ow, pubVersion)
	if res := sync(t, w); len(res.Conflicts) != 1 {
		t.Fatalf("expected a conflict, got %+v", res)
	}
	return dest, w, pr.Proposal
}

func conflicts(t *testing.T, w *proposal.Workspace) *proposal.ResolveSession {
	t.Helper()
	s, err := w.Conflicts()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func readEntry(t *testing.T, p *testpkg.Package, id string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(bitpkg.PackagePath(p.Root), "context", "arquitectura", id+".md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeProp(p *testpkg.Package) { p.Write(propVersion) }

func TestConflictsDescribeBothSides(t *testing.T) {
	_, w, _ := conflicted(t, writeProp)
	s := conflicts(t, w)
	if s.UpToDate || s.Version != "1.0.1" || len(s.Conflicts) != 1 {
		t.Fatalf("session %+v", s)
	}
	c := s.Conflicts[0]
	if c.Label() != "arch-pub" || c.Section != "arquitectura" || c.Base == nil || c.Proposal == nil || c.Current == nil {
		t.Fatalf("conflict %+v", c)
	}
	merged := string(c.Merged)
	for _, want := range []string{"<<<<<<< propuesta", "# Versión de la propuesta", "||||||| base", "=======", "# Versión publicada", ">>>>>>> versión actual"} {
		if !strings.Contains(merged, want) {
			t.Fatalf("merged lacks %q:\n%s", want, merged)
		}
	}
	if !strings.Contains(c.Describe(), "modificaron") {
		t.Fatalf("describe %q", c.Describe())
	}
}

func TestResolveKeepProposal(t *testing.T) {
	dest, w, pr := conflicted(t, writeProp)
	s := conflicts(t, w)
	res, err := w.Resolve(s, map[string]proposal.Resolution{s.Conflicts[0].Path: {Choice: proposal.KeepProposal}})
	if err != nil {
		t.Fatal(err)
	}
	if got := changeIDs(res.Changes); got != "arch-pub,arch-side" {
		t.Fatalf("changes %q", got)
	}
	if !strings.Contains(readEntry(t, dest, "arch-pub"), "Versión de la propuesta") {
		t.Fatal("work tree lacks the proposal's version")
	}
	if b := branch(t, w); b != pr.Branch {
		t.Fatalf("left on %s", b)
	}
	stored, _ := dest.Store.GetProposal(pr.Number)
	mainSHA, _ := w.Repo.ResolveCommit("refs/heads/main")
	if stored.BaseCommit != mainSHA || stored.BaseVersion != "1.0.1" {
		t.Fatalf("stored %+v", stored)
	}
	events, _ := dest.Store.ProposalEvents(pr.Number)
	last := events[len(events)-1]
	if last.Action != store.ActionResolve || !strings.Contains(last.Detail, "arch-pub=propuesta") {
		t.Fatalf("event %+v", last)
	}
	msg, _ := w.Repo.Run("log", "-1", "--format=%B")
	if !strings.Contains(msg, "Bita-Type: resolve") || !strings.Contains(msg, "Bita-Resolutions: arch-pub=propuesta") {
		t.Fatalf("commit message:\n%s", msg)
	}

	if s := conflicts(t, w); !s.UpToDate {
		t.Fatal("proposal not up to date after resolving")
	}
	if got := approve(t, w, "").Version.String(); got != "1.1.0" {
		t.Fatalf("approved as %s", got)
	}
	if !strings.Contains(fileAtMain(t, w, "context/arquitectura/arch-pub.md"), "Versión de la propuesta") {
		t.Fatal("main lacks the resolved entry")
	}
}

func TestResolveKeepCurrent(t *testing.T) {
	dest, w, _ := conflicted(t, writeProp)
	s := conflicts(t, w)
	res, err := w.Resolve(s, map[string]proposal.Resolution{s.Conflicts[0].Path: {Choice: proposal.KeepCurrent}})
	if err != nil {
		t.Fatal(err)
	}
	if got := changeIDs(res.Changes); got != "arch-side" {
		t.Fatalf("changes %q (arch-pub should be dropped)", got)
	}
	if !strings.Contains(readEntry(t, dest, "arch-pub"), "Versión publicada") {
		t.Fatal("work tree lacks the current version")
	}
}

func TestResolveCombine(t *testing.T) {
	dest, w, _ := conflicted(t, writeProp)
	s := conflicts(t, w)
	c := s.Conflicts[0]

	// Leftover markers and an invalid entry are rejected; nothing changes.
	head, _ := w.Repo.ResolveCommit("HEAD")
	bad := map[string][]byte{
		"marcadores": c.Merged,
		"id":         []byte(strings.Replace(string(c.Current), "id: arch-pub", "id: otra", 1)),
	}
	for name, content := range bad {
		if _, err := w.Resolve(s, map[string]proposal.Resolution{c.Path: {Choice: proposal.Combine, Content: content}}); err == nil {
			t.Fatalf("%s: invalid combination accepted", name)
		}
	}
	if _, err := w.Resolve(s, map[string]proposal.Resolution{c.Path: {Choice: proposal.Combine}}); err == nil {
		t.Fatal("empty combination accepted")
	}
	if now, _ := w.Repo.ResolveCommit("HEAD"); now != head {
		t.Fatal("a rejected resolution changed the proposal")
	}

	combined := strings.Replace(string(c.Current), "# Versión publicada", "# Versión combinada", 1)
	if _, err := w.Resolve(s, map[string]proposal.Resolution{c.Path: {Choice: proposal.Combine, Content: []byte(combined)}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readEntry(t, dest, "arch-pub"), "Versión combinada") {
		t.Fatal("work tree lacks the combined version")
	}
}

func TestResolveModifyDelete(t *testing.T) {
	dest, w, _ := conflicted(t, func(p *testpkg.Package) {
		if err := os.Remove(filepath.Join(bitpkg.PackagePath(p.Root), "context", "arquitectura", "arch-pub.md")); err != nil {
			t.Fatal(err)
		}
	})
	s := conflicts(t, w)
	c := s.Conflicts[0]
	if c.Proposal != nil || c.Current == nil || !strings.Contains(c.Describe(), "eliminó") {
		t.Fatalf("conflict %+v / %q", c, c.Describe())
	}
	res, err := w.Resolve(s, map[string]proposal.Resolution{c.Path: {Choice: proposal.KeepProposal}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(bitpkg.PackagePath(dest.Root), "context", "arquitectura", "arch-pub.md")); !os.IsNotExist(err) {
		t.Fatalf("entry still present: %v", err)
	}
	if got := changeIDs(res.Changes); got != "arch-pub,arch-side" {
		t.Fatalf("changes %q", got)
	}
}

func TestResolveErrors(t *testing.T) {
	_, w, _ := conflicted(t, writeProp)
	s := conflicts(t, w)

	if _, err := w.Resolve(s, nil); err == nil || !strings.Contains(err.Error(), "arch-pub") {
		t.Fatalf("missing decision: %v", err)
	}
	if _, err := w.Resolve(s, map[string]proposal.Resolution{s.Conflicts[0].Path: {Choice: "otra"}}); err == nil {
		t.Fatal("unknown choice accepted")
	}

	// A stale session (main moved since) is rejected.
	mainSHA, _ := w.Repo.ResolveCommit("refs/heads/main")
	tree, _ := w.Repo.Run("rev-parse", mainSHA+"^{tree}")
	moved, err := w.Repo.CommitTree(strings.TrimSpace(tree), "otra versión", mainSHA)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Repo.UpdateRef("refs/heads/main", moved, mainSHA, "test"); err != nil {
		t.Fatal(err)
	}
	keep := map[string]proposal.Resolution{s.Conflicts[0].Path: {Choice: proposal.KeepProposal}}
	if _, err := w.Resolve(s, keep); err == nil || !strings.Contains(err.Error(), "cambiaron mientras resolvías") {
		t.Fatalf("stale session: %v", err)
	}

	toMain(t, w)
	if _, err := w.Conflicts(); err == nil {
		t.Fatal("Conflicts on main should fail")
	}
}

func TestConflictsUpToDate(t *testing.T) {
	p, w := setup(t)
	p.Write(sideEntry)
	if _, err := w.Propose("x"); err != nil {
		t.Fatal(err)
	}
	s := conflicts(t, w)
	if !s.UpToDate || len(s.Conflicts) != 0 {
		t.Fatalf("session %+v", s)
	}
	if _, err := w.Resolve(s, nil); err == nil {
		t.Fatal("Resolve with no conflicts should fail")
	}
}
