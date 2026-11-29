package proposal

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/store"
)

// Choice is how a structural conflict is resolved.
type Choice string

// Resolution choices.
const (
	// KeepProposal keeps the proposal's version of the entry.
	KeepProposal Choice = "propuesta"
	// KeepCurrent keeps the current version's entry (drops the proposal's change).
	KeepCurrent Choice = "actual"
	// Combine uses content written by a person (usually from Conflict.Merged).
	Combine Choice = "combinada"
)

// Labels of the three sides in conflict markers.
const (
	ProposalLabel = "propuesta"
	BaseLabel     = "base"
	CurrentLabel  = "versión actual"
)

// Conflict is a file changed both by the proposal and by the current
// version since the proposal's base.
type Conflict struct {
	// Path is relative to .bitacora/. ID and Section are empty for files
	// outside the sections.
	Path, ID, Section string
	// Base, Proposal and Current are the file in each side; nil when it does
	// not exist there (never created, or deleted).
	Base, Proposal, Current []byte
	// Merged is the three-way merge with conflict markers, a starting point
	// to combine both versions.
	Merged []byte
}

// Label is how the conflict is shown: the entry ID or the file.
func (c *Conflict) Label() string {
	if c.ID != "" {
		return c.ID
	}
	return c.Path
}

// Describe says in words what each side did.
func (c *Conflict) Describe() string {
	switch {
	case c.Base == nil:
		return "la propuesta y la versión actual la crearon con contenido distinto"
	case c.Proposal == nil:
		return "la propuesta la eliminó y la versión actual la modificó"
	case c.Current == nil:
		return "la propuesta la modificó y la versión actual la eliminó"
	}
	return "la propuesta y la versión actual la modificaron"
}

// ResolveSession holds the conflicts between the checked-out proposal and
// main, computed by Conflicts and consumed by Resolve.
type ResolveSession struct {
	Proposal *store.Proposal
	// Version labels main (a version or Unpublished).
	Version string
	// UpToDate is true when the proposal already contains main.
	UpToDate  bool
	Conflicts []*Conflict

	head, main, mergeBase, tree string
}

// Conflicts computes the structural conflicts between the checked-out
// proposal and the current version (local main; bita sync brings it from the
// origin). The result is empty when the proposal can be updated cleanly.
func (w *Workspace) Conflicts() (*ResolveSession, error) {
	p, err := w.checkedOut()
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("no estás en una propuesta: los conflictos se resuelven en la propuesta en curso")
	}
	s := &ResolveSession{Proposal: p}
	if s.head, err = w.Repo.ResolveCommit("HEAD"); err != nil {
		return nil, err
	}
	if s.main, err = w.Repo.ResolveCommit("refs/heads/" + MainBranch); err != nil {
		return nil, err
	}
	if s.Version, err = w.versionAt(s.main); err != nil {
		return nil, err
	}
	if s.UpToDate, err = w.Repo.IsAncestor(s.main, s.head); err != nil || s.UpToDate {
		return s, err
	}
	if s.mergeBase, err = w.Repo.MergeBase(s.main, s.head); err != nil {
		return nil, err
	}
	tree, paths, err := w.Repo.MergeTreeConflicted(s.head, s.main)
	if err != nil {
		return nil, err
	}
	s.tree = tree
	for _, p := range paths {
		c := &Conflict{Path: p}
		if section, file, ok := bitpkg.SplitEntryPath(w.Settings, p); ok {
			c.Section, c.ID = section, strings.TrimSuffix(file, ".md")
		}
		if c.Base, err = w.fileAt(s.mergeBase, p); err != nil {
			return nil, err
		}
		if c.Proposal, err = w.fileAt(s.head, p); err != nil {
			return nil, err
		}
		if c.Current, err = w.fileAt(s.main, p); err != nil {
			return nil, err
		}
		if c.Merged, _, err = mergeFile(c); err != nil {
			return nil, err
		}
		s.Conflicts = append(s.Conflicts, c)
	}
	return s, nil
}

// fileAt returns the content of p in commit sha, or nil if it is not there.
func (w *Workspace) fileAt(sha, p string) ([]byte, error) {
	files, err := w.Repo.ListTree(sha, p)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if f == p {
			return w.Repo.ShowFile(sha, p)
		}
	}
	return nil, nil
}

// CheckResolution validates the content chosen for a conflict before it is
// committed: no conflict markers left and, for entries, a valid entry in the
// same place. nil content (delete the file) is always valid.
func (w *Workspace) CheckResolution(c *Conflict, content []byte) error {
	if content == nil {
		return nil
	}
	if hasMarkers(content) {
		return errors.New("todavía tiene marcadores de conflicto (<<<<<<< / >>>>>>>)")
	}
	switch {
	case c.ID != "":
		cfg, err := bitpkg.LoadConfig(w.Root)
		if err != nil {
			return err
		}
		e, err := bitpkg.ParseEntry(content)
		if err == nil {
			err = e.Validate(cfg, c.Section, path.Base(c.Path))
		}
		return err
	case c.Path == bitpkg.ConfigFile:
		var cfg bitpkg.Config
		if err := yaml.Unmarshal(content, &cfg); err != nil {
			return fmt.Errorf("%s: %w", bitpkg.ConfigFile, err)
		}
		return cfg.Validate()
	}
	return nil
}

// Content returns what a choice writes for c (nil = the file is removed).
func (c *Conflict) Content(choice Choice, combined []byte) ([]byte, error) {
	switch choice {
	case KeepProposal:
		return c.Proposal, nil
	case KeepCurrent:
		return c.Current, nil
	case Combine:
		if len(strings.TrimSpace(string(combined))) == 0 {
			return nil, fmt.Errorf("%s: la versión combinada está vacía; para eliminarla elige una de las versiones", c.Label())
		}
		return combined, nil
	}
	return nil, fmt.Errorf("resolución %q desconocida (usa %s, %s o %s)", choice, KeepProposal, KeepCurrent, Combine)
}

// Resolution is the decision for one conflict.
type Resolution struct {
	Choice Choice
	// Content is the combined file when Choice is Combine.
	Content []byte
}

// ResolvedEntry is one applied resolution.
type ResolvedEntry struct {
	Label  string
	Choice Choice
}

// ResolveResult describes the proposal after resolving.
type ResolveResult struct {
	Proposal *store.Proposal
	Version  string
	Resolved []ResolvedEntry
	// Changes are the proposal's changes against the current version.
	Changes []Change
}

// Resolve applies one resolution per conflict (keyed by Conflict.Path), all
// at once: it merges the current version into the proposal with the chosen
// content, leaves the proposal based on that version and records every
// decision. Nothing changes unless every conflict has a valid resolution.
func (w *Workspace) Resolve(s *ResolveSession, choices map[string]Resolution) (*ResolveResult, error) {
	if s.UpToDate || len(s.Conflicts) == 0 {
		return nil, errors.New("no hay conflictos que resolver")
	}
	p := s.Proposal
	files := map[string][]byte{}
	res := &ResolveResult{Proposal: p, Version: s.Version}
	var pending []string
	for _, c := range s.Conflicts {
		r, ok := choices[c.Path]
		if !ok {
			pending = append(pending, c.Label())
			continue
		}
		content, err := c.Content(r.Choice, r.Content)
		if err != nil {
			return nil, err
		}
		if err := w.CheckResolution(c, content); err != nil {
			return nil, fmt.Errorf("%s (%s): %w", c.Label(), r.Choice, err)
		}
		files[c.Path] = content
		res.Resolved = append(res.Resolved, ResolvedEntry{Label: c.Label(), Choice: r.Choice})
	}
	if len(pending) > 0 {
		return nil, fmt.Errorf("faltan conflictos por resolver: %s", strings.Join(pending, ", "))
	}

	// The proposal and main must not have moved since the conflicts were computed.
	head, err := w.Repo.ResolveCommit("HEAD")
	if err != nil {
		return nil, err
	}
	mainSHA, err := w.Repo.ResolveCommit("refs/heads/" + MainBranch)
	if err != nil {
		return nil, err
	}
	if head != s.head || mainSHA != s.main {
		return nil, errors.New("la propuesta o la versión actual cambiaron mientras resolvías; vuelve a ejecutar bita resolve")
	}
	status, err := w.Repo.Status()
	if err != nil {
		return nil, err
	}
	if err := w.checkClash(status, s.mergeBase, s.main); err != nil {
		return nil, err
	}
	tree, err := w.Repo.TreeWith(s.tree, files)
	if err != nil {
		return nil, err
	}

	decisions := make([]string, len(res.Resolved))
	for i, r := range res.Resolved {
		decisions[i] = fmt.Sprintf("%s=%s", r.Label, r.Choice)
	}
	msg := fmt.Sprintf("resuelve conflictos de %s con %s\n\nBita-Type: resolve\nBita-Proposal: %s\nBita-Base: %s\nBita-Resolutions: %s",
		p.ID(), s.Version, p.ID(), s.Version, strings.Join(decisions, ", "))
	detail := fmt.Sprintf("base %s (%s); %s", s.Version, short(s.main), strings.Join(decisions, ", "))
	if res.Changes, err = w.moveOnto(p, tree, s.head, s.main, s.Version, msg, store.ActionResolve, detail); err != nil {
		return nil, err
	}
	return res, nil
}

// hasMarkers reports whether content still has git conflict markers. A bare
// "=======" line is not enough: in Markdown it underlines a heading.
func hasMarkers(content []byte) bool {
	for _, line := range strings.Split(string(content), "\n") {
		if strings.HasPrefix(line, "<<<<<<< ") || strings.HasPrefix(line, ">>>>>>> ") || line == "<<<<<<<" || line == ">>>>>>>" {
			return true
		}
	}
	return false
}

// mergeFile merges the three sides of c with labeled diff3 markers.
func mergeFile(c *Conflict) ([]byte, bool, error) {
	return git.MergeFile(c.Proposal, c.Base, c.Current, ProposalLabel, BaseLabel, CurrentLabel)
}
