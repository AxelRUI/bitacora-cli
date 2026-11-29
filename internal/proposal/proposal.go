// Package proposal implements the contribution flow (handoff §7): a
// proposal is a branch of the package repo (bita/prop-N) plus its record in
// the metadata store; approving it merges it into main with a three-way
// merge and publishes a new version (tag vX.Y.Z).
//
// Everything is local for now: there is no server yet, so the rules here
// (who may approve) are enforced by the CLI only.
package proposal

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/store"
	"github.com/mothylag/bitacora-cli/internal/version"
)

// MainBranch is the branch that holds the current version of the package.
const MainBranch = "main"

// BranchPrefix starts every proposal branch.
const BranchPrefix = "bita/"

// Unpublished labels a base commit that has no version tag.
const Unpublished = "sin publicar"

var (
	// ErrNothingToPropose means the work tree has no changes.
	ErrNothingToPropose = errors.New("no hay cambios que proponer: crea o edita entradas primero")
	// ErrDirty means there are local changes that an operation would lose or mix in.
	ErrDirty = errors.New("tienes cambios sin proponer")
)

// Workspace is a package ready for the contribution flow.
type Workspace struct {
	Root     string
	Config   *bitpkg.Config
	Settings *bitpkg.Settings
	Repo     *git.Repo
	Store    *store.Store
}

// Open loads the package at root. st is its metadata store.
func Open(root string, st *store.Store) (*Workspace, error) {
	cfg, err := bitpkg.LoadConfig(root)
	if err != nil {
		return nil, err
	}
	settings, err := bitpkg.LoadSettings(root)
	if err != nil {
		return nil, err
	}
	repo, err := git.Open(bitpkg.PackagePath(root))
	if err != nil {
		return nil, fmt.Errorf("%s/: %w (ejecuta bita init)", bitpkg.Dir, err)
	}
	return &Workspace{Root: root, Config: cfg, Settings: settings, Repo: repo, Store: st}, nil
}

// Identity returns the email of whoever runs the command, as git would
// record it in a commit (user.email or GIT_AUTHOR_EMAIL).
func (w *Workspace) Identity() (string, error) { return w.Repo.AuthorEmail() }

// --- propose ----------------------------------------------------------------

// ProposeResult describes a created or updated proposal.
type ProposeResult struct {
	Proposal *store.Proposal
	// Updated is true when new changes were added to an existing proposal.
	Updated bool
	Changes []Change
	Bump    version.Bump
	// Reviewers maps each touched section to who may approve it (empty: anyone).
	Reviewers map[string][]string
	// Warnings are problems in entries the proposal does not touch.
	Warnings []bitpkg.Problem
}

// ValidationError lists the invalid entries that block a proposal.
type ValidationError struct{ Problems []bitpkg.Problem }

func (e *ValidationError) Error() string {
	var b strings.Builder
	b.WriteString("hay entradas inválidas; corrígelas y vuelve a proponer:")
	for _, p := range e.Problems {
		b.WriteString("\n  " + p.Error())
	}
	return b.String()
}

// Propose turns the local changes into a proposal. On main it creates a new
// proposal (and leaves the work tree on its branch); on a proposal branch it
// adds the new changes to that proposal.
func (w *Workspace) Propose(message string) (*ProposeResult, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return nil, errors.New("la propuesta necesita un mensaje (-m)")
	}
	email, err := w.Identity()
	if err != nil {
		return nil, err
	}
	branch, err := w.Repo.CurrentBranch()
	if err != nil {
		return nil, err
	}
	status, err := w.Repo.Status()
	if err != nil {
		return nil, err
	}
	switch {
	case branch == MainBranch:
		if len(status) == 0 {
			return nil, ErrNothingToPropose
		}
		return w.create(message, email, status)
	case strings.HasPrefix(branch, BranchPrefix+store.ProposalPrefix):
		p, err := w.Store.ProposalByBranch(branch)
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("la rama %s no corresponde a ninguna propuesta abierta", branch)
		}
		if err != nil {
			return nil, err
		}
		return w.update(p, message, email, status)
	case branch == "":
		return nil, fmt.Errorf("el repositorio del paquete no está en ninguna rama; vuelve a %s", MainBranch)
	default:
		return nil, fmt.Errorf("el paquete está en la rama %q, que no es de Bitácora; vuelve a %s", branch, MainBranch)
	}
}

// validate blocks on problems in the files being proposed and reports the
// rest as warnings.
func (w *Workspace) validate(status []git.FileStatus) ([]bitpkg.Problem, error) {
	cfg, err := bitpkg.LoadConfig(w.Root) // the proposal may change config.yml
	if err != nil {
		return nil, err
	}
	set, err := bitpkg.LoadEntries(w.Root, cfg, w.Settings)
	if err != nil {
		return nil, err
	}
	changed := map[string]bool{}
	for _, f := range status {
		changed[f.Path] = true
	}
	var blocking, warnings []bitpkg.Problem
	for _, p := range set.Problems {
		if changed[p.Path] {
			blocking = append(blocking, p)
		} else {
			warnings = append(warnings, p)
		}
	}
	if len(blocking) > 0 {
		return nil, &ValidationError{Problems: blocking}
	}
	return warnings, nil
}

func (w *Workspace) create(message, email string, status []git.FileStatus) (*ProposeResult, error) {
	warnings, err := w.validate(status)
	if err != nil {
		return nil, err
	}
	base, err := w.Repo.ResolveCommit("HEAD")
	if err != nil {
		return nil, err
	}
	n, err := w.Store.NextProposalNumber()
	if err != nil {
		return nil, err
	}
	p := &store.Proposal{Number: n, Message: message, Author: email, BaseCommit: base}
	p.Branch = BranchPrefix + p.ID()
	if exists, err := w.Repo.BranchExists(p.Branch); err != nil {
		return nil, err
	} else if exists {
		return nil, fmt.Errorf("ya existe la rama %s pero no hay propuesta registrada; bórrala o revisa %s/%s", p.Branch, bitpkg.Dir, bitpkg.StateDir)
	}
	if p.BaseVersion, err = w.versionAt(base); err != nil {
		return nil, err
	}

	if err := w.Repo.SwitchNew(p.Branch); err != nil {
		return nil, err
	}
	head, err := w.commit(p, message, base, "propose")
	if err != nil {
		// Back to main with the changes still in the work tree.
		_ = w.Repo.Switch(MainBranch)
		_ = w.Repo.DeleteBranch(p.Branch)
		return nil, err
	}
	p.HeadCommit = head
	changes, err := Analyze(w.Repo, w.Settings, base, head)
	if err != nil {
		return nil, err
	}
	p.Sections = Sections(w.Config, changes)
	if err := w.Store.CreateProposal(p, message); err != nil {
		return nil, err
	}
	return w.result(p, false, changes, warnings)
}

func (w *Workspace) update(p *store.Proposal, message, email string, status []git.FileStatus) (*ProposeResult, error) {
	head, err := w.Repo.ResolveCommit("HEAD")
	if err != nil {
		return nil, err
	}
	if len(status) == 0 && head == p.HeadCommit {
		return nil, fmt.Errorf("la propuesta %s no tiene cambios nuevos", p.ID())
	}
	var warnings []bitpkg.Problem
	if len(status) > 0 {
		if warnings, err = w.validate(status); err != nil {
			return nil, err
		}
		if head, err = w.commit(p, message, p.BaseCommit, "propose-update"); err != nil {
			return nil, err
		}
	}
	p.HeadCommit = head
	changes, err := Analyze(w.Repo, w.Settings, p.BaseCommit, head)
	if err != nil {
		return nil, err
	}
	p.Sections = Sections(w.Config, changes)
	if err := w.Store.UpdateProposal(p, email, message); err != nil {
		return nil, err
	}
	return w.result(p, true, changes, warnings)
}

// commit stages everything in the package and commits it with a structured
// message. base is used to list the affected entries.
func (w *Workspace) commit(p *store.Proposal, message, base, kind string) (string, error) {
	if err := w.Repo.Add("."); err != nil {
		return "", err
	}
	if staged, err := w.Repo.HasStagedChanges(); err != nil {
		return "", err
	} else if !staged {
		return "", ErrNothingToPropose
	}
	// Entries touched by the staged changes, for the commit trailer.
	diff, err := w.Repo.Run("diff", "--cached", "--name-only", "-z", "--no-renames")
	if err != nil {
		return "", err
	}
	var ids []string
	for _, f := range strings.Split(diff, "\x00") {
		if _, file, ok := bitpkg.SplitEntryPath(w.Settings, f); ok {
			ids = append(ids, strings.TrimSuffix(file, ".md"))
		}
	}
	msg := fmt.Sprintf("%s\n\nBita-Type: %s\nBita-Proposal: %s", message, kind, p.ID())
	if len(ids) > 0 {
		msg += "\nBita-Entries: " + strings.Join(ids, ", ")
	}
	if err := w.Repo.Commit(msg); err != nil {
		return "", err
	}
	return w.Repo.ResolveCommit("HEAD")
}

func (w *Workspace) result(p *store.Proposal, updated bool, changes []Change, warnings []bitpkg.Problem) (*ProposeResult, error) {
	cfg, err := w.publishedConfig()
	if err != nil {
		return nil, err
	}
	rev := map[string][]string{}
	for _, s := range p.Sections {
		rev[s] = cfg.Approvers(s)
	}
	return &ProposeResult{Proposal: p, Updated: updated, Changes: changes, Bump: BumpOf(changes), Reviewers: rev, Warnings: warnings}, nil
}

// --- approve ----------------------------------------------------------------

// ApproveResult describes an approved and published proposal.
type ApproveResult struct {
	Proposal *store.Proposal
	Changes  []Change
	Bump     version.Bump
	// Previous is the version published before ("" if none).
	Previous string
	Version  version.Version
	// SelfApproved is true when the approver is the proposal's author.
	SelfApproved bool
	// Unguarded are touched sections with no designated owners.
	Unguarded []string
	// Warnings are cleanup steps that failed after publishing.
	Warnings []string
}

// ConflictError means the proposal edits entries that changed in main
// since it was created (a structural conflict).
type ConflictError struct {
	Proposal string
	Entries  []string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("la propuesta %s tiene conflictos estructurales: estas entradas cambiaron en la versión actual desde que se propuso:\n  %s\nResuélvelos (bita sync / bita resolve) antes de aprobar.",
		e.Proposal, strings.Join(e.Entries, "\n  "))
}

// ForbiddenError means the approver is not an owner of some touched section.
type ForbiddenError struct {
	Approver string
	Sections map[string][]string // section -> its approvers
}

func (e *ForbiddenError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s no es responsable de todas las secciones de la propuesta:", e.Approver)
	keys := make([]string, 0, len(e.Sections))
	for s := range e.Sections {
		keys = append(keys, s)
	}
	sort.Strings(keys)
	for _, s := range keys {
		fmt.Fprintf(&b, "\n  %s: aprueba %s", SectionName(s), strings.Join(e.Sections[s], ", "))
	}
	return b.String()
}

// Pick returns the proposal to act on: the one named by id, else the one
// checked out, else the only open one.
func (w *Workspace) Pick(id string) (*store.Proposal, error) {
	if id != "" {
		n, err := store.ParseProposalID(id)
		if err != nil {
			return nil, err
		}
		return w.Store.GetProposal(n)
	}
	branch, err := w.Repo.CurrentBranch()
	if err != nil {
		return nil, err
	}
	if p, err := w.Store.ProposalByBranch(branch); err == nil {
		return p, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	open, err := w.Store.ListProposals(store.ProposalOpen)
	if err != nil {
		return nil, err
	}
	switch len(open) {
	case 0:
		return nil, errors.New("no hay propuestas abiertas")
	case 1:
		return open[0], nil
	}
	ids := make([]string, len(open))
	for i, p := range open {
		ids[i] = fmt.Sprintf("%s  %s (%s)", p.ID(), p.Message, p.Author)
	}
	return nil, fmt.Errorf("hay varias propuestas abiertas; indica cuál:\n  %s", strings.Join(ids, "\n  "))
}

// Approve merges proposal p into main and publishes the next version. The
// approver must own every section the proposal touches (per config.yml in
// main, not in the proposal).
func (w *Workspace) Approve(p *store.Proposal) (*ApproveResult, error) {
	if p.Status != store.ProposalOpen {
		return nil, fmt.Errorf("la propuesta %s ya está %s", p.ID(), p.Status)
	}
	email, err := w.Identity()
	if err != nil {
		return nil, err
	}
	head, err := w.Repo.ResolveCommit("refs/heads/" + p.Branch)
	if errors.Is(err, git.ErrUnknownRef) {
		return nil, fmt.Errorf("no existe la rama %s de la propuesta %s", p.Branch, p.ID())
	}
	if err != nil {
		return nil, err
	}
	mainSHA, err := w.Repo.ResolveCommit("refs/heads/" + MainBranch)
	if err != nil {
		return nil, err
	}

	current, err := w.Repo.CurrentBranch()
	if err != nil {
		return nil, err
	}
	if current == MainBranch || current == p.Branch {
		status, err := w.Repo.Status()
		if err != nil {
			return nil, err
		}
		if len(status) > 0 {
			hint := "propónlos (bita propose) o descártalos"
			if current == p.Branch {
				hint = "agrégalos a la propuesta con bita propose -m \"...\" o descártalos"
			}
			return nil, fmt.Errorf("%w en %s/; %s antes de aprobar", ErrDirty, bitpkg.Dir, hint)
		}
	}

	mergeBase, err := w.Repo.MergeBase(mainSHA, head)
	if err != nil {
		return nil, err
	}
	changes, err := Analyze(w.Repo, w.Settings, mergeBase, head)
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("la propuesta %s no tiene cambios respecto a la versión actual", p.ID())
	}

	// Authorization, against the owners currently published in main.
	cfg, err := w.publishedConfig()
	if err != nil {
		return nil, err
	}
	res := &ApproveResult{Proposal: p, Changes: changes, Bump: BumpOf(changes), SelfApproved: strings.EqualFold(email, p.Author)}
	denied := map[string][]string{}
	for _, s := range Sections(cfg, changes) {
		who := cfg.Approvers(s)
		switch {
		case len(who) == 0:
			res.Unguarded = append(res.Unguarded, s)
		case !containsFold(who, email):
			denied[s] = who
		}
	}
	if len(denied) > 0 {
		return nil, &ForbiddenError{Approver: email, Sections: denied}
	}

	// Three-way merge, without touching the work tree.
	tree, conflicts, err := w.Repo.MergeTree(mainSHA, head)
	if err != nil {
		return nil, err
	}
	if len(conflicts) > 0 {
		return nil, &ConflictError{Proposal: p.ID(), Entries: conflictLabels(w.Settings, conflicts)}
	}

	// Next version.
	tags, err := w.Repo.Tags()
	if err != nil {
		return nil, err
	}
	latest, _ := version.ParseRange("latest")
	res.Version = version.First
	if prev, _, ok := version.Highest(latest, tags); ok {
		res.Previous = prev.String()
		res.Version = prev.Next(max(res.Bump, version.Patch))
	}
	tag := res.Version.Tag()
	if _, err := w.Repo.ResolveCommit("refs/tags/" + tag); err == nil {
		return nil, fmt.Errorf("la versión %s ya existe", tag)
	}

	msg := fmt.Sprintf("aprueba %s: %s\n\nBita-Type: approve\nBita-Proposal: %s\nBita-Version: %s\nBita-Bump: %s\nBita-Author: %s\nBita-Approved-By: %s",
		p.ID(), p.Message, p.ID(), res.Version, res.Bump, p.Author, email)
	merge, err := w.Repo.CommitTree(tree, msg, mainSHA, head)
	if err != nil {
		return nil, err
	}
	if err := w.Repo.CreateTag(tag, merge, fmt.Sprintf("Versión %s\n\n%s: %s", res.Version, p.ID(), p.Message)); err != nil {
		return nil, err
	}
	if current == MainBranch {
		err = w.Repo.MergeFFOnly(merge)
	} else {
		err = w.Repo.UpdateRef("refs/heads/"+MainBranch, merge, mainSHA, "bita approve "+p.ID())
	}
	if err != nil {
		_, _ = w.Repo.Run("tag", "-d", tag)
		return nil, fmt.Errorf("no se pudo actualizar %s (¿cambió mientras tanto?): %w", MainBranch, err)
	}

	p.HeadCommit = head
	detail := fmt.Sprintf("versión %s (incremento %s)", res.Version, res.Bump)
	if res.SelfApproved {
		detail += "; auto-aprobada"
	}
	if err := w.Store.ApproveProposal(p, email, merge, res.Version.String(), detail); err != nil {
		return nil, err
	}

	// Cleanup: leave the work tree on main and drop the merged branch.
	if current == p.Branch {
		if err := w.Repo.Switch(MainBranch); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("no se pudo volver a %s: %v", MainBranch, err))
			return res, nil
		}
	}
	if err := w.Repo.DeleteBranch(p.Branch); err != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("no se pudo borrar la rama %s: %v", p.Branch, err))
	}
	return res, nil
}

// publishedConfig reads config.yml as it is in main, so a proposal cannot
// grant itself owners.
func (w *Workspace) publishedConfig() (*bitpkg.Config, error) {
	data, err := w.Repo.ShowFile("refs/heads/"+MainBranch, bitpkg.ConfigFile)
	if err != nil {
		return nil, fmt.Errorf("%s en %s: %w", bitpkg.ConfigFile, MainBranch, err)
	}
	var cfg bitpkg.Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("%s en %s: %w", bitpkg.ConfigFile, MainBranch, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// versionAt returns the highest version tagged at sha, or Unpublished.
func (w *Workspace) versionAt(sha string) (string, error) {
	tags, err := w.Repo.TagsAt(sha)
	if err != nil {
		return "", err
	}
	latest, _ := version.ParseRange("latest")
	if v, _, ok := version.Highest(latest, tags); ok {
		return v.String(), nil
	}
	return Unpublished, nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
