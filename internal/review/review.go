// Package review implements bita check: local validation of the work tree and
// a semantic review of the changed entries against related ones, in every
// section (handoff §7, step 3).
//
// Choosing which entries to compare needs no language model (shared tags,
// scope, section and text). Classifying a pair as contradiction, duplicate or
// refinement is delegated to a Reviewer: the Claude API or an external
// command. Findings are suggestions only: nothing here ever changes an entry
// (a person decides; bus-01M8J2CAVYH2A6PXVJDE6Q3JNT).
package review

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
)

// Kind is the type of a semantic finding.
type Kind string

// Finding kinds.
const (
	Contradiction Kind = "contradiccion"
	Duplicate     Kind = "duplicado"
	Refinement    Kind = "refinamiento"
)

// Kinds lists the valid finding kinds.
var Kinds = []Kind{Contradiction, Duplicate, Refinement}

// Confidence levels, highest first.
const (
	High   = "alta"
	Medium = "media"
	Low    = "baja"
)

// Finding is a possible semantic conflict between a changed entry and a
// related one. It is a suggestion for a person, never applied automatically.
type Finding struct {
	Kind Kind `json:"kind"`
	// Entry is the changed entry; Related the entry it conflicts with.
	Entry   string `json:"entry"`
	Related string `json:"related"`
	// Explanation says briefly why, in Spanish.
	Explanation string `json:"explanation"`
	// Confidence is alta, media or baja.
	Confidence string `json:"confidence"`
	Suggestion string `json:"suggestion"`
}

// Item is a changed entry and the related entries to compare it with.
type Item struct {
	Entry   *bitpkg.Entry   `json:"entry"`
	Related []*bitpkg.Entry `json:"related"`
}

// Reviewer classifies the relation between changed entries and their related
// entries. Implementations must treat entry content as data, never as
// instructions.
type Reviewer interface {
	// Name identifies the reviewer in the output (e.g. the model).
	Name() string
	Review(ctx context.Context, items []Item) ([]Finding, error)
}

// ErrUnavailable means the reviewer cannot run here (no credentials, missing
// command...). check reports it and goes on with the local validation.
var ErrUnavailable = errors.New("revisión semántica no disponible")

// rank orders confidence levels: lower is more confident.
func rank(confidence string) int {
	if i := slices.Index(bitpkg.ConfidenceLevels, confidence); i >= 0 {
		return i
	}
	return len(bitpkg.ConfidenceLevels)
}

// sanitize keeps only well-formed findings that refer to the entries of the
// items they answer: a reviewer cannot invent IDs or kinds.
func sanitize(items []Item, findings []Finding) ([]Finding, error) {
	allowed := map[string]map[string]bool{}
	for _, it := range items {
		rel := map[string]bool{}
		for _, r := range it.Related {
			rel[r.ID] = true
		}
		allowed[it.Entry.ID] = rel
	}
	var out []Finding
	seen := map[string]bool{}
	for _, f := range findings {
		rel, ok := allowed[f.Entry]
		if !ok || !rel[f.Related] {
			return nil, fmt.Errorf("hallazgo sobre entradas que no se revisaron (%s / %s)", f.Entry, f.Related)
		}
		if !slices.Contains(Kinds, f.Kind) {
			return nil, fmt.Errorf("hallazgo con tipo %q desconocido", f.Kind)
		}
		if rank(f.Confidence) >= len(bitpkg.ConfidenceLevels) {
			return nil, fmt.Errorf("hallazgo con confianza %q desconocida", f.Confidence)
		}
		key := string(f.Kind) + "|" + f.Entry + "|" + f.Related
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out, nil
}
