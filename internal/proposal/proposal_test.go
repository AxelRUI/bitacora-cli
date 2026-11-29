package proposal_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/proposal"
	"github.com/mothylag/bitacora-cli/internal/store"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
	"github.com/mothylag/bitacora-cli/internal/version"
)

func setup(t *testing.T) (*testpkg.Package, *proposal.Workspace) {
	t.Helper()
	p := testpkg.New(t) // main tagged v1.0.0, identity test@example.com
	w, err := proposal.Open(p.Root, p.Store)
	if err != nil {
		t.Fatal(err)
	}
	return p, w
}

func branch(t *testing.T, w *proposal.Workspace) string {
	t.Helper()
	b, err := w.Repo.CurrentBranch()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func toMain(t *testing.T, w *proposal.Workspace) {
	t.Helper()
	if err := w.Repo.Switch(proposal.MainBranch); err != nil {
		t.Fatal(err)
	}
}

func fileAtMain(t *testing.T, w *proposal.Workspace, path string) string {
	t.Helper()
	data, err := w.Repo.ShowFile("refs/heads/main", path)
	if err != nil {
		t.Fatalf("%s not in main: %v", path, err)
	}
	return string(data)
}

func approve(t *testing.T, w *proposal.Workspace, id string) *proposal.ApproveResult {
	t.Helper()
	prop, err := w.Pick(id)
	if err != nil {
		t.Fatal(err)
	}
	res, err := w.Approve(prop)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestProposeAndApproveNewEntry(t *testing.T) {
	p, w := setup(t)
	p.Write(testpkg.Entry{ID: "conv-nueva", Section: "convenciones", Layer: "publica", Body: "# Commits en español"})

	res, err := w.Propose("convención de commits")
	if err != nil {
		t.Fatal(err)
	}
	prop := res.Proposal
	if prop.ID() != "prop-1" || res.Updated || prop.BaseVersion != "1.0.0" || res.Bump != version.Minor {
		t.Fatalf("result = %+v / %+v", res, prop)
	}
	if len(res.Changes) != 1 || res.Changes[0].Kind != proposal.KindNew || res.Changes[0].ID != "conv-nueva" || res.Changes[0].Title != "Commits en español" {
		t.Fatalf("changes = %+v", res.Changes)
	}
	if got := branch(t, w); got != "bita/prop-1" {
		t.Fatalf("branch = %q", got)
	}
	if _, err := w.Repo.ShowFile("refs/heads/main", "context/convenciones/conv-nueva.md"); err == nil {
		t.Fatal("proposal leaked into main before approval")
	}
	if len(res.Reviewers["convenciones"]) != 0 {
		t.Fatalf("reviewers = %v", res.Reviewers)
	}

	ar := approve(t, w, "")
	if ar.Version.String() != "1.1.0" || ar.Previous != "1.0.0" || !ar.SelfApproved || len(ar.Unguarded) != 1 {
		t.Fatalf("approve = %+v", ar)
	}
	if got := branch(t, w); got != "main" {
		t.Fatalf("after approve branch = %q", got)
	}
	if exists, _ := w.Repo.BranchExists("bita/prop-1"); exists {
		t.Fatal("proposal branch not deleted")
	}
	fileAtMain(t, w, "context/convenciones/conv-nueva.md")
	tagged, err := w.Repo.ResolveCommit("refs/tags/v1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	mainSHA, _ := w.Repo.ResolveCommit("refs/heads/main")
	if tagged != mainSHA {
		t.Fatal("tag v1.1.0 is not at main")
	}
	if st, _ := w.Repo.Status(); len(st) != 0 {
		t.Fatalf("dirty work tree after approve: %v", st)
	}

	got, err := p.Store.GetProposal(1)
	if err != nil || got.Status != store.ProposalApproved || got.Version != "1.1.0" || got.ApprovedBy != "test@example.com" || got.MergeCommit != mainSHA {
		t.Fatalf("stored = %+v, %v", got, err)
	}
	evs, _ := p.Store.ProposalEvents(1)
	if len(evs) != 2 || evs[0].Action != store.ActionPropose || evs[1].Action != store.ActionApprove || !strings.Contains(evs[1].Detail, "auto-aprobada") {
		t.Fatalf("events = %+v", evs)
	}
	if _, err := w.Approve(got); err == nil {
		t.Fatal("approved twice")
	}
}

func TestProposeNothing(t *testing.T) {
	_, w := setup(t)
	if _, err := w.Propose("nada"); !errors.Is(err, proposal.ErrNothingToPropose) {
		t.Fatalf("err = %v", err)
	}
	if _, err := w.Propose("  "); err == nil {
		t.Fatal("empty message accepted")
	}
}

func TestProposeRejectsInvalidEntries(t *testing.T) {
	p, w := setup(t)
	p.Write(testpkg.Entry{ID: "conv-mala", Section: "convenciones", Layer: "secreta", Body: "# x"})
	p.Write(testpkg.Entry{ID: "conv-huerfana", Section: "convenciones", Layer: "publica", Extra: "supersedes: [no-existe]\n", Body: "# y"})
	_, err := w.Propose("mal")
	var verr *proposal.ValidationError
	if !errors.As(err, &verr) || len(verr.Problems) != 2 || !strings.Contains(err.Error(), "secreta") || !strings.Contains(err.Error(), "no-existe") {
		t.Fatalf("err = %v", err)
	}
	if got := branch(t, w); got != "main" {
		t.Fatalf("branch = %q", got)
	}
	if n, _ := p.Store.NextProposalNumber(); n != 1 {
		t.Fatal("invalid proposal was recorded")
	}
}

func TestUpdateProposal(t *testing.T) {
	p, w := setup(t)
	p.Write(testpkg.Entry{ID: "conv-a", Section: "convenciones", Layer: "publica", Body: "# A"})
	if _, err := w.Propose("primera"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Propose("otra vez"); err == nil || !strings.Contains(err.Error(), "no tiene cambios nuevos") {
		t.Fatalf("err = %v", err)
	}
	p.Write(testpkg.Entry{ID: "conv-b", Section: "convenciones", Layer: "publica", Body: "# B"})
	res, err := w.Propose("agrega B")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || res.Proposal.ID() != "prop-1" || len(res.Changes) != 2 {
		t.Fatalf("update = %+v", res)
	}
	if ar := approve(t, w, "prop-1"); ar.Version.String() != "1.1.0" {
		t.Fatalf("version = %s", ar.Version)
	}
	fileAtMain(t, w, "context/convenciones/conv-b.md")
}

func TestSupersedeIsMajor(t *testing.T) {
	p, w := setup(t)
	p.Write(testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Status: bitpkg.StatusSuperseded, Body: "# La comunicación interna usa gRPC"})
	p.Write(testpkg.Entry{ID: "arch-v2", Section: "arquitectura", Layer: "publica", Extra: "supersedes: [arch-pub]\n", Body: "# La comunicación interna usa eventos"})
	res, err := w.Propose("eventos en vez de gRPC")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]proposal.Kind{}
	for _, c := range res.Changes {
		kinds[c.ID] = c.Kind
	}
	if res.Bump != version.Major || kinds["arch-pub"] != proposal.KindSuperseded || kinds["arch-v2"] != proposal.KindNew {
		t.Fatalf("bump %s, kinds %v", res.Bump, kinds)
	}
	if ar := approve(t, w, ""); ar.Version.String() != "2.0.0" {
		t.Fatalf("version = %s", ar.Version)
	}
}

func TestEditIsPatch(t *testing.T) {
	p, w := setup(t)
	p.Write(testpkg.Entry{ID: "bus-int", Section: "logica-negocio", Layer: "interna", Extra: "tags: [cobro]\n",
		Body: "# El cobro se reintenta tres veces\n\nLos reintentos usan backoff exponencial con jitter."})
	res, err := w.Propose("aclara backoff")
	if err != nil {
		t.Fatal(err)
	}
	if res.Bump != version.Patch || res.Changes[0].Kind != proposal.KindModified {
		t.Fatalf("res = %+v", res)
	}
	if ar := approve(t, w, ""); ar.Version.String() != "1.0.1" {
		t.Fatalf("version = %s", ar.Version)
	}
}

func TestFirstVersion(t *testing.T) {
	p, w := setup(t)
	if _, err := p.Repo.Run("tag", "-d", "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	p.Write(testpkg.Entry{ID: "conv-a", Section: "convenciones", Layer: "publica", Body: "# A"})
	res, err := w.Propose("primera")
	if err != nil {
		t.Fatal(err)
	}
	if res.Proposal.BaseVersion != proposal.Unpublished {
		t.Fatalf("base = %q", res.Proposal.BaseVersion)
	}
	if ar := approve(t, w, ""); ar.Version != version.First || ar.Previous != "" {
		t.Fatalf("approve = %+v", ar)
	}
}

func TestConcurrentEditConflicts(t *testing.T) {
	p, w := setup(t)
	edit := func(body string) {
		p.Write(testpkg.Entry{ID: "arch-pub", Section: "arquitectura", Layer: "publica", Extra: "tags: [grpc]\ncritical: true\n", Body: body})
	}
	edit("# La comunicación interna usa gRPC\n\nMotivo: latencia.")
	if _, err := w.Propose("versión A"); err != nil {
		t.Fatal(err)
	}
	toMain(t, w)
	edit("# La comunicación interna usa gRPC\n\nMotivo: contratos tipados.")
	if _, err := w.Propose("versión B"); err != nil {
		t.Fatal(err)
	}
	toMain(t, w)

	if _, err := w.Pick(""); err == nil || !strings.Contains(err.Error(), "varias propuestas") {
		t.Fatalf("pick = %v", err)
	}
	approve(t, w, "prop-1")
	prop2, _ := w.Pick("prop-2")
	_, err := w.Approve(prop2)
	var cerr *proposal.ConflictError
	if !errors.As(err, &cerr) || len(cerr.Entries) != 1 || !strings.Contains(cerr.Entries[0], "arch-pub") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(fileAtMain(t, w, "context/arquitectura/arch-pub.md"), "latencia") {
		t.Fatal("main changed by a conflicting approval")
	}
	if _, err := w.Repo.ResolveCommit("refs/tags/v1.0.2"); err == nil {
		t.Fatal("version published despite conflict")
	}
}

func TestNonConflictingProposalsBothMerge(t *testing.T) {
	p, w := setup(t)
	p.Write(testpkg.Entry{ID: "conv-a", Section: "convenciones", Layer: "publica", Body: "# A"})
	if _, err := w.Propose("A"); err != nil {
		t.Fatal(err)
	}
	toMain(t, w)
	p.Write(testpkg.Entry{ID: "conv-b", Section: "convenciones", Layer: "publica", Body: "# B"})
	if _, err := w.Propose("B"); err != nil {
		t.Fatal(err)
	}
	// Approve prop-1 while standing on prop-2's branch.
	approve(t, w, "prop-1")
	if got := branch(t, w); got != "bita/prop-2" {
		t.Fatalf("branch = %q", got)
	}
	if ar := approve(t, w, "prop-2"); ar.Version.String() != "1.2.0" {
		t.Fatalf("version = %s", ar.Version)
	}
	fileAtMain(t, w, "context/convenciones/conv-a.md")
	fileAtMain(t, w, "context/convenciones/conv-b.md")
}

func TestOwnersEnforced(t *testing.T) {
	p, w := setup(t)
	cfg := w.Config
	cfg.Owners = map[string][]string{"arquitectura": {"jefa@example.com"}}
	if err := bitpkg.SaveConfig(p.Root, cfg); err != nil {
		t.Fatal(err)
	}
	p.Commit("")

	// The proposal also tries to make its author an owner: it must not count.
	cfg.Owners["arquitectura"] = append(cfg.Owners["arquitectura"], "test@example.com")
	if err := bitpkg.SaveConfig(p.Root, cfg); err != nil {
		t.Fatal(err)
	}
	p.Write(testpkg.Entry{ID: "arch-x", Section: "arquitectura", Layer: "publica", Body: "# X"})
	res, err := w.Propose("me hago responsable")
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Reviewers["arquitectura"]; len(got) != 1 || got[0] != "jefa@example.com" {
		t.Fatalf("reviewers = %v", res.Reviewers)
	}
	_, err = w.Approve(res.Proposal)
	var ferr *proposal.ForbiddenError
	if !errors.As(err, &ferr) || ferr.Sections["arquitectura"] == nil {
		t.Fatalf("err = %v", err)
	}

	// The owner can approve.
	t.Setenv("GIT_AUTHOR_EMAIL", "JEFA@example.com")
	ar := approve(t, w, "")
	if ar.SelfApproved || len(ar.Unguarded) != 1 || ar.Unguarded[0] != "" {
		t.Fatalf("approve = %+v", ar)
	}
}

func TestApproveRefusesDirtyTree(t *testing.T) {
	p, w := setup(t)
	p.Write(testpkg.Entry{ID: "conv-a", Section: "convenciones", Layer: "publica", Body: "# A"})
	if _, err := w.Propose("A"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bitpkg.PackagePath(p.Root), "AGENTS.md"), []byte("cambiado\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prop, _ := w.Pick("")
	if _, err := w.Approve(prop); !errors.Is(err, proposal.ErrDirty) {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigOwnersValidation(t *testing.T) {
	cfg := bitpkg.NewConfig("pagos")
	cfg.Owners = map[string][]string{"no-existe": {"a@b.c"}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("unknown section accepted")
	}
	cfg.Owners = map[string][]string{"arquitectura": {"sin-arroba"}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("bad email accepted")
	}
	cfg.Owners = map[string][]string{"arquitectura": {"a@b.c"}, "*": {"admin@b.c", "A@b.c"}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := cfg.Approvers("arquitectura"); len(got) != 2 {
		t.Fatalf("approvers = %v", got)
	}
	if got := cfg.Approvers("convenciones"); len(got) != 2 || got[0] != "admin@b.c" {
		t.Fatalf("approvers = %v", got)
	}
}
