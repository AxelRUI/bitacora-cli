package proposal_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/proposal"
	"github.com/mothylag/bitacora-cli/internal/store"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

// cloned clones origin's package into a new directory and opens it.
func cloned(t *testing.T, origin *testpkg.Package) (*testpkg.Package, *proposal.Workspace) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "clon")
	if _, err := bitpkg.Clone(root, bitpkg.PackagePath(origin.Root)); err != nil {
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
	w, err := proposal.Open(root, st)
	if err != nil {
		t.Fatal(err)
	}
	return &testpkg.Package{T: t, Root: root, Repo: repo, Store: st}, w
}

// publish writes e in origin, proposes it and approves it.
func publish(t *testing.T, origin *testpkg.Package, ow *proposal.Workspace, e testpkg.Entry) string {
	t.Helper()
	origin.Write(e)
	if _, err := ow.Propose("publica " + e.ID); err != nil {
		t.Fatal(err)
	}
	return approve(t, ow, "").Version.String()
}

func sync(t *testing.T, w *proposal.Workspace) *proposal.SyncResult {
	t.Helper()
	res, err := w.Sync()
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func changeIDs(changes []proposal.Change) string {
	ids := make([]string, len(changes))
	for i, c := range changes {
		ids[i] = c.Label()
	}
	return strings.Join(ids, ",")
}

var extraEntry = testpkg.Entry{ID: "conv-new", Section: "convenciones", Layer: "publica", Body: "# Errores con %w\n"}

func TestSyncLocalOnly(t *testing.T) {
	_, w := setup(t)
	res := sync(t, w)
	if res.Remote != "" || res.MainUpdated || res.Version != "1.0.0" || res.Proposal != nil {
		t.Fatalf("result %+v", res)
	}
}

func TestSyncFastForwardsMain(t *testing.T) {
	origin, ow := setup(t)
	dest, w := cloned(t, origin)

	res := sync(t, w)
	if res.Remote == "" || res.MainUpdated || res.Version != "1.0.0" {
		t.Fatalf("up to date: %+v", res)
	}

	if v := publish(t, origin, ow, extraEntry); v != "1.1.0" {
		t.Fatalf("origin published %s", v)
	}
	// A local, not yet proposed entry survives the sync.
	dest.Write(testpkg.Entry{ID: "arch-local", Section: "arquitectura", Layer: "publica", Body: "# Local\n"})

	res = sync(t, w)
	if !res.MainUpdated || res.Version != "1.1.0" || changeIDs(res.MainChanges) != "conv-new" {
		t.Fatalf("result %+v", res)
	}
	for _, f := range []string{"context/convenciones/conv-new.md", "context/arquitectura/arch-local.md"} {
		if _, err := os.Stat(filepath.Join(bitpkg.PackagePath(dest.Root), f)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
}

func TestSyncDirtyClash(t *testing.T) {
	origin, ow := setup(t)
	dest, w := cloned(t, origin)
	before, _ := w.Repo.ResolveCommit("refs/heads/main")

	publish(t, origin, ow, testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Cambio en origen\n"})
	dest.Write(testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Cambio local\n"})

	_, err := w.Sync()
	if !errors.Is(err, proposal.ErrDirty) || !strings.Contains(err.Error(), "arch-pub") {
		t.Fatalf("got %v", err)
	}
	if after, _ := w.Repo.ResolveCommit("refs/heads/main"); after != before {
		t.Fatal("main moved despite the clash")
	}
}

func TestSyncUpdatesProposal(t *testing.T) {
	origin, ow := setup(t)
	dest, w := cloned(t, origin)

	dest.Write(testpkg.Entry{ID: "arch-mine", Section: "arquitectura", Layer: "publica", Body: "# Mía\n"})
	pr, err := w.Propose("mi entrada")
	if err != nil {
		t.Fatal(err)
	}
	publish(t, origin, ow, extraEntry)

	res := sync(t, w)
	if !res.MainUpdated || !res.ProposalUpdated || res.Version != "1.1.0" || len(res.Conflicts) > 0 {
		t.Fatalf("result %+v", res)
	}
	if got := changeIDs(res.ProposalChanges); got != "arch-mine" {
		t.Fatalf("proposal changes %q", got)
	}
	if b := branch(t, w); b != pr.Proposal.Branch {
		t.Fatalf("left on %s", b)
	}
	if _, err := os.Stat(filepath.Join(bitpkg.PackagePath(dest.Root), "context/convenciones/conv-new.md")); err != nil {
		t.Fatal("main's entry missing in the proposal work tree")
	}
	stored, err := dest.Store.GetProposal(pr.Proposal.Number)
	if err != nil {
		t.Fatal(err)
	}
	mainSHA, _ := w.Repo.ResolveCommit("refs/heads/main")
	if stored.BaseVersion != "1.1.0" || stored.BaseCommit != mainSHA || stored.HeadCommit == pr.Proposal.HeadCommit {
		t.Fatalf("stored %+v", stored)
	}
	events, _ := dest.Store.ProposalEvents(pr.Proposal.Number)
	if events[len(events)-1].Action != store.ActionSync {
		t.Fatalf("events %+v", events)
	}

	// A second sync is a no-op; the proposal still approves cleanly.
	if res := sync(t, w); res.MainUpdated || res.ProposalUpdated {
		t.Fatalf("second sync %+v", res)
	}
	if got := approve(t, w, "").Version.String(); got != "1.2.0" {
		t.Fatalf("approved as %s", got)
	}
}

func TestSyncConflict(t *testing.T) {
	origin, ow := setup(t)
	dest, w := cloned(t, origin)

	dest.Write(testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Versión de la propuesta\n"})
	pr, err := w.Propose("edita arch-pub")
	if err != nil {
		t.Fatal(err)
	}
	publish(t, origin, ow, testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Body: "# Versión publicada\n"})

	res := sync(t, w)
	if !res.MainUpdated || res.ProposalUpdated || len(res.Conflicts) != 1 || !strings.HasPrefix(res.Conflicts[0], "arch-pub") {
		t.Fatalf("result %+v", res)
	}
	head, _ := w.Repo.ResolveCommit("HEAD")
	if head != pr.Proposal.HeadCommit {
		t.Fatal("proposal changed despite the conflict")
	}
}

// Without a remote, sync moves the checked-out proposal onto a main that
// advanced locally (another proposal was approved).
func TestSyncLocalProposal(t *testing.T) {
	p, w := setup(t)
	p.Write(testpkg.Entry{ID: "arch-one", Section: "arquitectura", Layer: "publica", Body: "# Uno\n"})
	first, err := w.Propose("uno")
	if err != nil {
		t.Fatal(err)
	}
	toMain(t, w)
	p.Write(extraEntry)
	if _, err := w.Propose("dos"); err != nil {
		t.Fatal(err)
	}
	approve(t, w, "")
	if err := w.Repo.Switch(first.Proposal.Branch); err != nil {
		t.Fatal(err)
	}

	res := sync(t, w)
	if res.Remote != "" || !res.ProposalUpdated || res.Version != "1.1.0" || changeIDs(res.ProposalChanges) != "arch-one" {
		t.Fatalf("result %+v", res)
	}
}
