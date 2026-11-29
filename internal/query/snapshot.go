package query

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
)

// Snapshot is the package as it is in one commit. It is immutable, so it can
// be cached and shared by every session pinned to that commit.
type Snapshot struct {
	Commit  string
	Config  *bitpkg.Config
	Entries []*bitpkg.Entry // valid entries, in section order then by ID
	byID    map[string]*bitpkg.Entry
	// Warnings describe files skipped because they are not valid entries.
	// They name paths only, never content.
	Warnings []string
}

// loadSnapshot reads the package in commit sha straight from git objects: the
// working tree, uncommitted changes and later commits do not affect it.
func loadSnapshot(repo *git.Repo, sha string) (*Snapshot, error) {
	data, err := repo.ShowFile(sha, bitpkg.ConfigFile)
	if err != nil {
		return nil, fmt.Errorf("commit %s sin %s: %w", short(sha), bitpkg.ConfigFile, err)
	}
	var cfg bitpkg.Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("%s en %s: %w", bitpkg.ConfigFile, short(sha), err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	settings := bitpkg.DefaultSettings()
	if data, err := repo.ShowFile(sha, bitpkg.SettingsFile); err == nil {
		if err := json.Unmarshal(data, settings); err != nil {
			return nil, fmt.Errorf("%s en %s: %w", bitpkg.SettingsFile, short(sha), err)
		}
	}
	if err := settings.Validate(); err != nil {
		return nil, err
	}
	ctxDir := path.Clean(strings.ReplaceAll(settings.ContextDir, `\`, "/"))

	files, err := repo.ListTree(sha, ctxDir)
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{Commit: sha, Config: &cfg, byID: map[string]*bitpkg.Entry{}}
	order := map[string]int{}
	for i, s := range cfg.Sections {
		order[s] = i
	}
	for _, f := range files {
		rel := strings.TrimPrefix(f, ctxDir+"/")
		section, file, ok := strings.Cut(rel, "/")
		if !ok || strings.Contains(file, "/") || !strings.HasSuffix(file, ".md") {
			continue // .gitkeep, nested folders, other files
		}
		if _, declared := order[section]; !declared {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: carpeta de sección no declarada en %s", f, bitpkg.ConfigFile))
			continue
		}
		data, err := repo.ShowFile(sha, f)
		if err != nil {
			return nil, err
		}
		e, err := bitpkg.ParseEntry(data)
		if err == nil {
			err = e.Validate(&cfg, section, file)
		}
		if err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: %v", f, err))
			continue
		}
		if _, dup := snap.byID[e.ID]; dup {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: id %s repetido", f, e.ID))
			continue
		}
		snap.byID[e.ID] = e
		snap.Entries = append(snap.Entries, e)
	}
	sort.SliceStable(snap.Entries, func(i, j int) bool {
		a, b := snap.Entries[i], snap.Entries[j]
		if a.Section != b.Section {
			return order[a.Section] < order[b.Section]
		}
		return a.ID < b.ID
	})
	return snap, nil
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// view is a snapshot as seen by one consumer: only the layers it may read.
type view struct {
	snap   *Snapshot
	layers map[string]bool
}

func (v view) visible(e *bitpkg.Entry) bool { return v.layers[e.Layer] }

func (v view) entries() []*bitpkg.Entry {
	var out []*bitpkg.Entry
	for _, e := range v.snap.Entries {
		if v.visible(e) {
			out = append(out, e)
		}
	}
	return out
}

func (v view) get(id string) (*bitpkg.Entry, bool) {
	e, ok := v.snap.byID[id]
	if !ok || !v.visible(e) {
		return nil, false
	}
	return e, true
}

// supersededBy returns the visible entries that list id in supersedes.
func (v view) supersededBy(id string) []string {
	var out []string
	for _, e := range v.entries() {
		for _, s := range e.Supersedes {
			if s == id {
				out = append(out, e.ID)
				break
			}
		}
	}
	return out
}

// LoadSnapshot reads the package as it is in commit sha (see loadSnapshot).
func LoadSnapshot(repo *git.Repo, sha string) (*Snapshot, error) { return loadSnapshot(repo, sha) }

// Get returns the valid entry with the given ID in the snapshot.
func (s *Snapshot) Get(id string) (*bitpkg.Entry, bool) {
	e, ok := s.byID[id]
	return e, ok
}
