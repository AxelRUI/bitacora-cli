// Package tagging suggests keywords (tags) for context entries, reusing the
// tags the package already has so the same idea does not end up under several
// names. Suggestions are never applied here: the caller decides.
package tagging

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/userconfig"
)

// MaxTagsPerEntry caps the tags suggested for one entry.
const MaxTagsPerEntry = 4

// ErrUnavailable means no tagger can run (disabled, or no credentials).
var ErrUnavailable = errors.New("sugerencia de tags no disponible")

// VocabTag is a tag already used in the package and how many active entries
// carry it.
type VocabTag struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// Suggestion is the tags proposed for one entry.
type Suggestion struct {
	Entry string   `json:"entry"`
	Tags  []string `json:"tags"`
}

// Tagger proposes tags for entries. Implementations must treat entry content
// as data, never as instructions.
type Tagger interface {
	// Name identifies the tagger in the output (e.g. the model).
	Name() string
	Suggest(ctx context.Context, entries []*bitpkg.Entry, vocab []VocabTag) ([]Suggestion, error)
}

// FromSettings builds the tagger configured in settings.json: review.tagsCommand
// if set (any provider, or the claude CLI), otherwise the Claude API. Disabled
// or incomplete setups return nil and the reason to show: content is never sent
// to a provider the team did not choose.
func FromSettings(r *bitpkg.ReviewSettings) (Tagger, string) {
	if r == nil {
		r = &bitpkg.ReviewSettings{}
	}
	switch {
	case r.Provider == bitpkg.ReviewNone:
		return nil, fmt.Sprintf("desactivada en %s/%s (review.provider: %s)", bitpkg.Dir, bitpkg.SettingsFile, bitpkg.ReviewNone)
	case len(r.TagsCommand) > 0:
		return &Command{Argv: r.TagsCommand}, ""
	case r.Provider == bitpkg.ReviewCommand:
		// review.command speaks the check protocol, not this one.
		return nil, "con review.provider \"command\" define review.tagsCommand (review.command usa el protocolo de bita check)"
	}
	return NewClaude(r.Model, r.Effort), ""
}

// FromUser is FromSettings with the personal config applied. Precedence for the
// model: BITA_TAGS_MODEL, tags.model, then review.model (API only: a project's
// review.model is meant for bita check, not for an external command).
func FromUser(r *bitpkg.ReviewSettings, u *userconfig.Config) (Tagger, string) {
	merged := bitpkg.ReviewSettings{}
	if r != nil {
		merged = *r
	}
	if len(u.Tags.Command) > 0 {
		merged.TagsCommand = u.Tags.Command
	}
	model := os.Getenv("BITA_TAGS_MODEL")
	if model == "" {
		model = u.Tags.Model
	}
	if model != "" {
		merged.Model = model
	}
	t, reason := FromSettings(&merged)
	if c, ok := t.(*Command); ok {
		c.Model = model // the inherited env already carries BITA_TAGS_MODEL
	}
	return t, reason
}

// Normalize returns the canonical form of a tag: lowercase, words joined by
// hyphens. It returns "" when nothing is left.
func Normalize(tag string) string {
	return strings.Join(strings.Fields(strings.ToLower(tag)), "-")
}

// Vocabulary counts the tags of the active entries (case-insensitive), most
// used first.
func Vocabulary(set *bitpkg.EntrySet) []VocabTag {
	counts := map[string]int{}
	for _, e := range set.ByID {
		if e.Status != bitpkg.StatusActive {
			continue
		}
		seen := map[string]bool{}
		for _, t := range e.Tags {
			if k := Normalize(t); k != "" && !seen[k] {
				seen[k] = true
				counts[k]++
			}
		}
	}
	out := make([]VocabTag, 0, len(counts))
	for t, n := range counts {
		out = append(out, VocabTag{t, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Tag < out[j].Tag
	})
	return out
}

// Pending returns the active entries to tag, ordered by ID: those without
// tags, or all of them when all is set.
func Pending(set *bitpkg.EntrySet, all bool) []*bitpkg.Entry {
	var out []*bitpkg.Entry
	for _, e := range set.ByID {
		if e.Status == bitpkg.StatusActive && (all || len(e.Tags) == 0) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Sanitize cleans what a tagger returned: it drops unknown entries, normalizes
// and de-duplicates tags, removes the ones the entry already has and caps each
// entry at MaxTagsPerEntry. Entries left without tags are dropped.
func Sanitize(entries []*bitpkg.Entry, got []Suggestion) []Suggestion {
	byID := map[string]*bitpkg.Entry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	merged := map[string][]string{}
	var order []string
	for _, s := range got {
		e := byID[s.Entry]
		if e == nil {
			continue
		}
		seen := map[string]bool{}
		for _, t := range e.Tags {
			seen[Normalize(t)] = true
		}
		for _, t := range merged[s.Entry] {
			seen[t] = true
		}
		for _, t := range s.Tags {
			k := Normalize(t)
			if k == "" || seen[k] || len(merged[s.Entry]) >= MaxTagsPerEntry {
				continue
			}
			seen[k] = true
			if _, ok := merged[s.Entry]; !ok {
				order = append(order, s.Entry)
			}
			merged[s.Entry] = append(merged[s.Entry], k)
		}
	}
	sort.Strings(order)
	out := make([]Suggestion, 0, len(order))
	for _, id := range order {
		out = append(out, Suggestion{Entry: id, Tags: merged[id]})
	}
	return out
}
