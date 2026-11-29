package review

import (
	"slices"
	"sort"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/query"
)

// DefaultMaxRelated caps the entries compared with each changed entry, to
// keep the semantic review cheap (handoff §12: cost).
const DefaultMaxRelated = 5

// Relation weights. An entry needs relatedThreshold to be a candidate:
// sharing a tag, or a scope plus some text, or clearly similar text.
const (
	weightTag        = 3.0
	weightScope      = 2.0
	weightSection    = 0.5
	weightTitleText  = 6.0
	weightBodyText   = 4.0
	relatedThreshold = 1.5
	minTermLen       = 4 // shorter words are mostly Spanish function words
)

// Related returns up to max active entries of pool related to e, most
// related first, across every section. Entries e replaces are skipped: they
// are retired on purpose.
func Related(e *bitpkg.Entry, pool []*bitpkg.Entry, max int) []*bitpkg.Entry {
	if max <= 0 {
		max = DefaultMaxRelated
	}
	title, body := words(e.Title), words(e.Body)
	tags, scope := folded(e.Tags), folded(e.Scope)
	type scored struct {
		e     *bitpkg.Entry
		score float64
	}
	var cands []scored
	for _, o := range pool {
		if o.ID == e.ID || o.Status != bitpkg.StatusActive || slices.Contains(e.Supersedes, o.ID) || slices.Contains(o.Supersedes, e.ID) {
			continue
		}
		s := weightTag*float64(overlap(tags, folded(o.Tags))) +
			weightScope*float64(overlap(scope, folded(o.Scope))) +
			weightTitleText*jaccard(title, words(o.Title)) +
			weightBodyText*jaccard(body, words(o.Body))
		if o.Section == e.Section {
			s += weightSection
		}
		if s >= relatedThreshold {
			cands = append(cands, scored{o, s})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].e.ID < cands[j].e.ID
	})
	out := make([]*bitpkg.Entry, 0, min(max, len(cands)))
	for _, c := range cands[:min(max, len(cands))] {
		out = append(out, c.e)
	}
	return out
}

// words returns the distinct significant folded words of text.
func words(text string) map[string]bool {
	out := map[string]bool{}
	for _, t := range query.Terms(text) {
		if len([]rune(t)) >= minTermLen {
			out[t] = true
		}
	}
	return out
}

func folded(list []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range list {
		for _, t := range query.Terms(s) {
			out[t] = true
		}
	}
	return out
}

func overlap(a, b map[string]bool) int {
	n := 0
	for k := range a {
		if b[k] {
			n++
		}
	}
	return n
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := overlap(a, b)
	return float64(inter) / float64(len(a)+len(b)-inter)
}
