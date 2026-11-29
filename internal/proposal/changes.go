package proposal

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/version"
)

// Kind is what happened to an entry (or a package file) in a proposal.
type Kind string

// Change kinds.
const (
	KindNew        Kind = "nueva"
	KindModified   Kind = "modificada"
	KindSuperseded Kind = "reemplazada"
	KindObsoleted  Kind = "obsoleta"
	KindDeleted    Kind = "eliminada"
	// KindPackage is a file outside the sections (config.yml, AGENTS.md...).
	KindPackage Kind = "paquete"
)

// Change is one changed entry or package file, with the version increment
// it implies.
type Change struct {
	Kind Kind
	// ID and Section are empty for package files.
	ID      string
	Section string
	// Path is relative to .bitacora/.
	Path  string
	Title string
	Bump  version.Bump
}

// Label is how the change is shown to people: the entry ID or the file.
func (c Change) Label() string {
	if c.ID != "" {
		return c.ID
	}
	return c.Path
}

// Analyze lists what changed between commits from and to, entry by entry.
func Analyze(repo *git.Repo, s *bitpkg.Settings, from, to string) ([]Change, error) {
	diff, err := repo.DiffNames(from, to)
	if err != nil {
		return nil, err
	}
	var out []Change
	for _, d := range diff {
		section, file, isEntry := bitpkg.SplitEntryPath(s, d.Path)
		if !isEntry {
			if strings.HasPrefix(d.Path, s.ContextSlash()+"/") {
				continue // .gitkeep and other non-entry files inside sections
			}
			b := version.Patch
			if d.Path == bitpkg.ConfigFile {
				b = version.Minor
			}
			out = append(out, Change{Kind: KindPackage, Path: d.Path, Bump: b})
			continue
		}
		c := Change{Section: section, ID: strings.TrimSuffix(file, ".md"), Path: d.Path}
		before := entryAt(repo, from, d.Path)
		after := entryAt(repo, to, d.Path)
		switch {
		case d.Status == "A" || before == nil && after != nil:
			c.Kind, c.Bump = KindNew, version.Minor
			if after != nil && len(after.Supersedes) > 0 {
				c.Bump = version.Major
			}
		case d.Status == "D" || after == nil:
			c.Kind, c.Bump = KindDeleted, version.Patch
			if before == nil || before.Status == bitpkg.StatusActive {
				c.Bump = version.Major
			}
		default:
			c.Kind, c.Bump = KindModified, version.Patch
			if before.Status == bitpkg.StatusActive {
				switch after.Status {
				case bitpkg.StatusSuperseded:
					c.Kind, c.Bump = KindSuperseded, version.Major
				case bitpkg.StatusObsolete:
					c.Kind, c.Bump = KindObsoleted, version.Major
				}
			}
			if added(before.Supersedes, after.Supersedes) {
				c.Bump = version.Major
			}
		}
		switch {
		case after != nil:
			c.Title = after.Title
		case before != nil:
			c.Title = before.Title
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].ID == "") != (out[j].ID == "") {
			return out[i].ID != "" // entries first, package files last
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// entryAt parses the entry at path in commit sha; nil if it does not exist
// there or is not a valid entry.
func entryAt(repo *git.Repo, sha, p string) *bitpkg.Entry {
	data, err := repo.ShowFile(sha, p)
	if err != nil {
		return nil
	}
	e, err := bitpkg.ParseEntry(data)
	if err != nil {
		return nil
	}
	return e
}

// added reports whether after has an ID that before lacks.
func added(before, after []string) bool {
	for _, id := range after {
		found := false
		for _, b := range before {
			if b == id {
				found = true
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
}

// BumpOf is the version increment of a set of changes: the largest one.
func BumpOf(changes []Change) version.Bump {
	b := version.NoBump
	for _, c := range changes {
		b = max(b, c.Bump)
	}
	return b
}

// Sections returns the sections touched by changes, in config order, with ""
// last when package files changed.
func Sections(cfg *bitpkg.Config, changes []Change) []string {
	touched := map[string]bool{}
	for _, c := range changes {
		touched[c.Section] = true
	}
	var out []string
	for _, s := range cfg.Sections {
		if touched[s] {
			out = append(out, s)
			delete(touched, s)
		}
	}
	var rest []string
	for s := range touched {
		if s != "" {
			rest = append(rest, s) // sections no longer declared
		}
	}
	sort.Strings(rest)
	out = append(out, rest...)
	if touched[""] {
		out = append(out, "")
	}
	return out
}

// SectionName is how a section is shown; "" means the package files.
func SectionName(s string) string {
	if s == "" {
		return "archivos del paquete"
	}
	return s
}

// conflictLabels maps conflicting paths to entry IDs where possible.
func conflictLabels(s *bitpkg.Settings, paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if section, file, ok := bitpkg.SplitEntryPath(s, p); ok {
			out = append(out, fmt.Sprintf("%s (%s)", strings.TrimSuffix(file, ".md"), section))
		} else {
			out = append(out, path.Clean(p))
		}
	}
	return out
}
