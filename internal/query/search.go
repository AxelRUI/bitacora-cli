package query

import (
	"sort"
	"strings"
	"unicode"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
)

// Simple text search (handoff §10.7): case- and accent-insensitive term
// matching over ID, title, tags, scope and body, weighted by field. Entries
// matching more distinct terms rank first.

// Field weights.
const (
	weightID    = 10
	weightTitle = 4
	weightTag   = 4
	weightScope = 2
	weightBody  = 1
)

const snippetMax = 240

var accentFolder = strings.NewReplacer(
	"á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n",
	"Á", "a", "É", "e", "Í", "i", "Ó", "o", "Ú", "u", "Ü", "u", "Ñ", "n",
)

func fold(s string) string { return strings.ToLower(accentFolder.Replace(s)) }

// terms splits a query into distinct folded words of 2+ characters.
func terms(q string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range strings.FieldsFunc(fold(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '/' && r != '.'
	}) {
		w = strings.Trim(w, "-_/.")
		if len([]rune(w)) < 2 || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

func search(entries []*bitpkg.Entry, req SearchRequest) []SearchHit {
	ts := terms(req.Query)
	if len(ts) == 0 {
		return nil
	}
	type scored struct {
		hit     SearchHit
		matched int
	}
	var res []scored
	for _, e := range entries {
		if req.Section != "" && e.Section != req.Section {
			continue
		}
		if !req.IncludeInactive && e.Status != bitpkg.StatusActive {
			continue
		}
		id, title, body := fold(e.ID), fold(e.Title), fold(e.Body)
		tags, scope := foldAll(e.Tags), foldAll(e.Scope)
		var score float64
		matched := 0
		for _, t := range ts {
			s := 0.0
			if id == t {
				s += weightID
			}
			if strings.Contains(title, t) {
				s += weightTitle
			}
			for _, tag := range tags {
				if strings.Contains(tag, t) {
					s += weightTag
					break
				}
			}
			for _, sc := range scope {
				if strings.Contains(sc, t) {
					s += weightScope
					break
				}
			}
			if n := strings.Count(body, t); n > 0 {
				s += weightBody * float64(min(n, 3))
			}
			if s > 0 {
				matched++
				score += s
			}
		}
		if matched == 0 {
			continue
		}
		res = append(res, scored{
			hit: SearchHit{
				ID: e.ID, Section: e.Section, Status: e.Status, Title: e.Title,
				Snippet: snippet(e.Body, ts), Score: score,
			},
			matched: matched,
		})
	}
	sort.SliceStable(res, func(i, j int) bool {
		if res[i].matched != res[j].matched {
			return res[i].matched > res[j].matched
		}
		if res[i].hit.Score != res[j].hit.Score {
			return res[i].hit.Score > res[j].hit.Score
		}
		return res[i].hit.ID < res[j].hit.ID
	})
	limit := req.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	limit = min(limit, MaxSearchLimit)
	hits := make([]SearchHit, 0, min(limit, len(res)))
	for i := 0; i < len(res) && i < limit; i++ {
		hits = append(hits, res[i].hit)
	}
	return hits
}

func foldAll(l []string) []string {
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = fold(s)
	}
	return out
}

// snippet returns the first body line (not a heading) that contains a term,
// or the first content line.
func snippet(body string, ts []string) string {
	var first string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if first == "" {
			first = line
		}
		fl := fold(line)
		for _, t := range ts {
			if strings.Contains(fl, t) {
				return truncate(line)
			}
		}
	}
	return truncate(first)
}

func truncate(s string) string {
	r := []rune(s)
	if len(r) <= snippetMax {
		return s
	}
	return string(r[:snippetMax-1]) + "…"
}

// Terms splits text into distinct case- and accent-folded words of 2+
// characters, as the search does.
func Terms(text string) []string { return terms(text) }
