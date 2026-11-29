package proposal

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/store"
)

// Remote is the name of the package's origin remote (set by bita clone).
const Remote = "origin"

// SyncResult describes what Sync brought in.
type SyncResult struct {
	// Remote is the origin URL without credentials ("" for a local-only package).
	Remote string
	// MainUpdated is true when main moved forward to the origin's version;
	// MainChanges are the entries that came with it.
	MainUpdated bool
	MainChanges []Change
	// MainAhead is true when local main has commits the origin lacks.
	MainAhead bool
	// Version labels main after the sync (a version or Unpublished).
	Version string

	// Proposal is the proposal checked out, if any.
	Proposal *store.Proposal
	// ProposalUpdated is true when the proposal was moved onto the new main.
	ProposalUpdated bool
	// ProposalChanges are the proposal's changes against main after the sync.
	ProposalChanges []Change
	// Conflicts are entries changed both by the proposal and by main since
	// the proposal's base: the proposal was left untouched.
	Conflicts []string
}

// Sync brings the package up to date: it fetches the origin (if any) and
// fast-forwards main to its version, then, if a proposal is checked out,
// merges the new main into it so it is based on the current version.
// Local changes not yet proposed are kept unless they touch the same files as
// the incoming changes.
func (w *Workspace) Sync() (*SyncResult, error) {
	p, err := w.checkedOut()
	if err != nil {
		return nil, err
	}
	res := &SyncResult{Proposal: p}
	branch := MainBranch
	if p != nil {
		branch = p.Branch
	}
	status, err := w.Repo.Status()
	if err != nil {
		return nil, err
	}
	mainSHA, err := w.Repo.ResolveCommit("refs/heads/" + MainBranch)
	if err != nil {
		return nil, err
	}

	// 1. main <- origin/main (fast-forward only).
	url, err := w.Repo.RemoteURL(Remote)
	if err != nil {
		return nil, err
	}
	if url != "" {
		res.Remote = bitpkg.RedactSource(url)
		if mainSHA, err = w.syncMain(res, branch == MainBranch, status, mainSHA); err != nil {
			return nil, err
		}
	}
	if res.Version, err = w.versionAt(mainSHA); err != nil {
		return nil, err
	}
	if res.Proposal == nil {
		return res, nil
	}

	// 2. proposal <- main (three-way merge).
	head, err := w.Repo.ResolveCommit("HEAD")
	if err != nil {
		return nil, err
	}
	upToDate, err := w.Repo.IsAncestor(mainSHA, head)
	if err != nil {
		return nil, err
	}
	if upToDate {
		res.ProposalChanges, err = Analyze(w.Repo, w.Settings, mainSHA, head)
		return res, err
	}
	tree, conflicts, err := w.Repo.MergeTree(head, mainSHA)
	if err != nil {
		return nil, err
	}
	if len(conflicts) > 0 {
		res.Conflicts = conflictLabels(w.Settings, conflicts)
		return res, nil
	}
	mergeBase, err := w.Repo.MergeBase(mainSHA, head)
	if err != nil {
		return nil, err
	}
	if err := w.checkClash(status, mergeBase, mainSHA); err != nil {
		return nil, err
	}
	msg := fmt.Sprintf("sync %s con %s\n\nBita-Type: sync\nBita-Proposal: %s\nBita-Base: %s",
		p.ID(), res.Version, p.ID(), res.Version)
	detail := fmt.Sprintf("base %s (%s)", res.Version, short(mainSHA))
	if res.ProposalChanges, err = w.moveOnto(p, tree, head, mainSHA, res.Version, msg, store.ActionSync, detail); err != nil {
		return nil, err
	}
	res.ProposalUpdated = true
	return res, nil
}

// checkedOut returns the open proposal checked out, or nil when the package
// is on main. Any other branch (or a detached HEAD) is an error.
func (w *Workspace) checkedOut() (*store.Proposal, error) {
	branch, err := w.Repo.CurrentBranch()
	if err != nil {
		return nil, err
	}
	switch {
	case branch == MainBranch:
		return nil, nil
	case strings.HasPrefix(branch, BranchPrefix+store.ProposalPrefix):
		p, err := w.Store.ProposalByBranch(branch)
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("la rama %s no corresponde a ninguna propuesta abierta", branch)
		}
		return p, err
	case branch == "":
		return nil, fmt.Errorf("el repositorio del paquete no está en ninguna rama; vuelve a %s", MainBranch)
	default:
		return nil, fmt.Errorf("el paquete está en la rama %q, que no es de Bitácora; vuelve a %s", branch, MainBranch)
	}
}

// moveOnto commits tree as the merge of the proposal's head and mainSHA,
// fast-forwards the checked-out proposal branch to it and records the new
// base in the store. It returns the proposal's changes against mainSHA.
func (w *Workspace) moveOnto(p *store.Proposal, tree, head, mainSHA, ver, msg, action, detail string) ([]Change, error) {
	email, err := w.Identity()
	if err != nil {
		return nil, err
	}
	merge, err := w.Repo.CommitTree(tree, msg, head, mainSHA)
	if err != nil {
		return nil, err
	}
	if err := w.Repo.MergeFFOnly(merge); err != nil {
		return nil, fmt.Errorf("no se pudo actualizar la propuesta %s: %w", p.ID(), err)
	}
	changes, err := Analyze(w.Repo, w.Settings, mainSHA, merge)
	if err != nil {
		return nil, err
	}
	p.BaseCommit, p.BaseVersion, p.HeadCommit = mainSHA, ver, merge
	p.Sections = Sections(w.Config, changes)
	if err := w.Store.RebaseProposal(p, email, action, detail); err != nil {
		return nil, err
	}
	return changes, nil
}

// syncMain fetches the origin and fast-forwards main to its main. onMain
// tells whether main is checked out (its work tree must be updated too).
// It returns main's commit after the sync.
func (w *Workspace) syncMain(res *SyncResult, onMain bool, status []git.FileStatus, mainSHA string) (string, error) {
	if err := w.Repo.Fetch(Remote); err != nil {
		return "", fmt.Errorf("no se pudo traer la versión actual de %s: %w", res.Remote, err)
	}
	remoteSHA, err := w.Repo.ResolveCommit("refs/remotes/" + Remote + "/" + MainBranch)
	if errors.Is(err, git.ErrUnknownRef) {
		return "", fmt.Errorf("el origen %s no tiene la rama %s", res.Remote, MainBranch)
	}
	if err != nil || remoteSHA == mainSHA {
		return mainSHA, err
	}
	ff, err := w.Repo.IsAncestor(mainSHA, remoteSHA)
	if err != nil {
		return "", err
	}
	if !ff {
		behind, err := w.Repo.IsAncestor(remoteSHA, mainSHA)
		if err != nil {
			return "", err
		}
		if behind {
			res.MainAhead = true
			return mainSHA, nil
		}
		return "", fmt.Errorf("%s local y el de %s divergieron: tienes versiones publicadas localmente que el origen no tiene y viceversa", MainBranch, res.Remote)
	}
	if res.MainChanges, err = Analyze(w.Repo, w.Settings, mainSHA, remoteSHA); err != nil {
		return "", err
	}
	if onMain {
		if err := w.checkClash(status, mainSHA, remoteSHA); err != nil {
			return "", err
		}
		err = w.Repo.MergeFFOnly(remoteSHA)
	} else {
		err = w.Repo.UpdateRef("refs/heads/"+MainBranch, remoteSHA, mainSHA, "bita sync")
	}
	if err != nil {
		return "", fmt.Errorf("no se pudo actualizar %s: %w", MainBranch, err)
	}
	res.MainUpdated = true
	return remoteSHA, nil
}

// checkClash fails with ErrDirty when local, not yet proposed changes touch
// files that also changed between from and to: updating the work tree would
// overwrite them.
func (w *Workspace) checkClash(status []git.FileStatus, from, to string) error {
	if len(status) == 0 {
		return nil
	}
	incoming, err := w.Repo.DiffNames(from, to)
	if err != nil {
		return err
	}
	changed := map[string]bool{}
	for _, c := range incoming {
		changed[c.Path] = true
	}
	var clash []string
	for _, f := range status {
		if changed[f.Path] {
			clash = append(clash, f.Path)
		}
	}
	if len(clash) == 0 {
		return nil
	}
	return fmt.Errorf("%w que tocan lo mismo que la versión actual:\n  %s\nAgrégalos a una propuesta (bita propose -m \"...\") o descártalos y vuelve a ejecutar bita sync",
		ErrDirty, strings.Join(conflictLabels(w.Settings, clash), "\n  "))
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
