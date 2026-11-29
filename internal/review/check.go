package review

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/query"
	"github.com/mothylag/bitacora-cli/internal/version"
)

// MainBranch holds the current version of the package.
const MainBranch = "main"

// Options configure Check.
type Options struct {
	// Reviewer classifies findings; nil skips the semantic review, and
	// SkipReason says why.
	Reviewer   Reviewer
	SkipReason string
	// MinConfidence hides less confident findings (default media).
	MinConfidence string
	// MaxRelated caps related entries per changed entry (default 5).
	MaxRelated int
}

// Report is the result of a check.
type Report struct {
	// Version labels the current version compared against ("" if unpublished).
	Version string
	// Entries counts the valid entries in the work tree.
	Entries int
	// Problems are invalid entry files; they make the check fail.
	Problems []bitpkg.Problem
	// Warnings are structural inconsistencies that do not block.
	Warnings []string
	// Changed are the active entries new or modified against the current version.
	Changed []*bitpkg.Entry
	// Items are the changed entries that have related entries to compare.
	Items []Item
	// Reviewer names the semantic reviewer that ran ("" if none).
	Reviewer string
	// Skipped says why the semantic review did not run, when it did not.
	Skipped string
	// Findings are the semantic findings at or above MinConfidence; Hidden
	// counts the ones below.
	Findings []Finding
	Hidden   int
}

// OK reports whether the check passed (no invalid entries).
func (r *Report) OK() bool { return len(r.Problems) == 0 }

// Check validates the work tree of the package at root and reviews the
// changed entries against related ones from every section. It never writes.
func Check(ctx context.Context, root string, cfg *bitpkg.Config, s *bitpkg.Settings, repo *git.Repo, opts Options) (*Report, error) {
	set, err := bitpkg.LoadEntries(root, cfg, s)
	if err != nil {
		return nil, err
	}
	rep := &Report{Entries: len(set.ByID), Problems: set.Problems, Warnings: structural(set)}

	mainSHA, err := repo.ResolveCommit("refs/heads/" + MainBranch)
	if err != nil {
		return nil, fmt.Errorf("el paquete no tiene la rama %s: %w", MainBranch, err)
	}
	if rep.Version, err = versionAt(repo, mainSHA); err != nil {
		return nil, err
	}
	current, err := query.LoadSnapshot(repo, mainSHA)
	if err != nil {
		return nil, err
	}

	// Changed: active entries whose file differs from the current version.
	ids := make([]string, 0, len(set.ByID))
	for id := range set.ByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e := set.ByID[id]
		if e.Status != bitpkg.StatusActive {
			continue
		}
		changed, err := differs(root, repo, mainSHA, set.Paths[id])
		if err != nil {
			return nil, err
		}
		if changed {
			rep.Changed = append(rep.Changed, e)
		}
	}

	pool, err := comparePool(repo, set, current, mainSHA)
	if err != nil {
		return nil, err
	}
	for _, e := range rep.Changed {
		if rel := Related(e, pool, opts.MaxRelated); len(rel) > 0 {
			rep.Items = append(rep.Items, Item{Entry: e, Related: rel})
		}
	}

	switch {
	case opts.Reviewer == nil:
		rep.Skipped = opts.SkipReason
	case len(rep.Items) == 0:
		rep.Reviewer = opts.Reviewer.Name() // nothing to ask
	default:
		findings, err := opts.Reviewer.Review(ctx, rep.Items)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			rep.Skipped = err.Error()
			break
		}
		rep.Reviewer = opts.Reviewer.Name()
		rep.Findings, rep.Hidden = filter(findings, opts.MinConfidence)
	}
	return rep, nil
}

// differs reports whether the entry file at rel (relative to .bitacora/)
// differs from its version in commit sha (or does not exist there).
func differs(root string, repo *git.Repo, sha, rel string) (bool, error) {
	files, err := repo.ListTree(sha, rel)
	if err != nil {
		return false, err
	}
	if !slices.Contains(files, rel) {
		return true, nil
	}
	old, err := repo.ShowFile(sha, rel)
	if err != nil {
		return false, err
	}
	cur, err := readPackageFile(root, rel)
	if err != nil {
		return false, err
	}
	return !bytes.Equal(normalize(old), normalize(cur)), nil
}

func normalize(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }

// comparePool is what changed entries are compared with: the work tree's
// active entries plus entries published in the current version after the
// work tree's base (so an unsynced proposal still meets them). Entries the
// work tree deleted on purpose are not brought back.
func comparePool(repo *git.Repo, set *bitpkg.EntrySet, current *query.Snapshot, mainSHA string) ([]*bitpkg.Entry, error) {
	var pool []*bitpkg.Entry
	for _, e := range set.ByID {
		if e.Status == bitpkg.StatusActive {
			pool = append(pool, e)
		}
	}
	head, err := repo.ResolveCommit("HEAD")
	if err != nil || head == mainSHA {
		return pool, err
	}
	base, err := repo.MergeBase(mainSHA, head)
	if err != nil {
		return nil, err
	}
	var baseSnap *query.Snapshot
	if base != mainSHA {
		if baseSnap, err = query.LoadSnapshot(repo, base); err != nil {
			return nil, err
		}
	}
	for _, e := range current.Entries {
		if _, local := set.ByID[e.ID]; local || e.Status != bitpkg.StatusActive {
			continue
		}
		if baseSnap != nil {
			if _, existed := baseSnap.Get(e.ID); existed {
				continue // deleted in the work tree
			}
		}
		pool = append(pool, e)
	}
	return pool, nil
}

// structural lists consistency problems between entries that do not make
// them invalid but are almost always mistakes.
func structural(set *bitpkg.EntrySet) []string {
	ids := make([]string, 0, len(set.ByID))
	for id := range set.ByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	replacedBy := map[string][]string{}
	for _, id := range ids {
		for _, t := range set.ByID[id].Supersedes {
			replacedBy[t] = append(replacedBy[t], id)
		}
	}
	var out []string
	for _, id := range ids {
		e := set.ByID[id]
		if e.Title == bitpkg.NewEntryTitle {
			out = append(out, fmt.Sprintf("%s conserva el título de la plantilla", id))
		}
		switch e.Status {
		case bitpkg.StatusActive:
			for _, t := range e.Supersedes {
				if o, ok := set.ByID[t]; ok && o.Status == bitpkg.StatusActive {
					out = append(out, fmt.Sprintf("%s reemplaza a %s, pero %s sigue vigente; márcala con bita supersede %s --by %s", id, t, t, t, id))
				}
			}
		case bitpkg.StatusSuperseded:
			if len(replacedBy[id]) == 0 {
				out = append(out, fmt.Sprintf("%s está reemplazada, pero ninguna entrada la lista en supersedes", id))
			}
		}
	}
	return out
}

// filter keeps findings at or above minConfidence, most confident first.
func filter(findings []Finding, minConfidence string) ([]Finding, int) {
	if minConfidence == "" {
		minConfidence = Medium
	}
	limit := rank(minConfidence)
	var keep []Finding
	hidden := 0
	for _, f := range findings {
		if rank(f.Confidence) <= limit {
			keep = append(keep, f)
		} else {
			hidden++
		}
	}
	sort.SliceStable(keep, func(i, j int) bool {
		if keep[i].Entry != keep[j].Entry {
			return keep[i].Entry < keep[j].Entry
		}
		return rank(keep[i].Confidence) < rank(keep[j].Confidence)
	})
	return keep, hidden
}

func versionAt(repo *git.Repo, sha string) (string, error) {
	tags, err := repo.TagsAt(sha)
	if err != nil {
		return "", err
	}
	latest, _ := version.ParseRange("latest")
	if v, _, ok := version.Highest(latest, tags); ok {
		return v.String(), nil
	}
	return "", nil
}

func readPackageFile(root, rel string) ([]byte, error) {
	return os.ReadFile(filepath.Join(bitpkg.PackagePath(root), filepath.FromSlash(rel)))
}

// FromSettings builds the reviewer configured in settings.json. When the
// review is disabled it returns nil and the reason to show.
func FromSettings(r *bitpkg.ReviewSettings) (Reviewer, string) {
	if r == nil {
		r = &bitpkg.ReviewSettings{}
	}
	switch r.Provider {
	case bitpkg.ReviewNone:
		return nil, fmt.Sprintf("desactivada en %s/%s (review.provider: %s)", bitpkg.Dir, bitpkg.SettingsFile, bitpkg.ReviewNone)
	case bitpkg.ReviewCommand:
		return &Command{Argv: r.Command}, ""
	}
	return NewClaude(r.Model, r.Effort), ""
}
