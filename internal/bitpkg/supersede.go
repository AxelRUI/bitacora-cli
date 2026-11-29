package bitpkg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrEntryNotFound means no valid entry has the given ID in the work tree.
var ErrEntryNotFound = errors.New("no existe la entrada")

// SupersedeResult describes what Supersede changed.
type SupersedeResult struct {
	Old, New *Entry
	// OldPath and NewPath are relative to .bitacora/.
	OldPath, NewPath string
	// Changed is false when the entry was already superseded by New.
	Changed bool
}

// Supersede marks entry id as superseded by entry by: id gets
// status: superseded and by lists id in supersedes. Neither file is deleted.
// When reason is not empty it is appended to the body of id, so the history
// keeps why it was replaced.
func Supersede(root string, cfg *Config, s *Settings, id, by, reason string) (*SupersedeResult, error) {
	if id == by {
		return nil, errors.New("una entrada no puede reemplazarse a sí misma")
	}
	set, err := LoadEntries(root, cfg, s)
	if err != nil {
		return nil, err
	}
	old, err := lookup(set, id)
	if err != nil {
		return nil, err
	}
	repl, err := lookup(set, by)
	if err != nil {
		return nil, err
	}
	res := &SupersedeResult{Old: old, New: repl, OldPath: set.Paths[id], NewPath: set.Paths[by]}

	if old.Status == StatusSuperseded && slices.Contains(repl.Supersedes, id) {
		return res, nil // already done
	}
	switch old.Status {
	case StatusSuperseded:
		var who []string
		for oid, e := range set.ByID {
			if slices.Contains(e.Supersedes, id) {
				who = append(who, oid)
			}
		}
		slices.Sort(who)
		if len(who) == 0 {
			return nil, fmt.Errorf("%s ya está reemplazada", id)
		}
		return nil, fmt.Errorf("%s ya está reemplazada por %s", id, strings.Join(who, ", "))
	case StatusObsolete:
		return nil, fmt.Errorf("%s está obsoleta; solo se reemplazan entradas vigentes", id)
	}
	if repl.Status != StatusActive {
		return nil, fmt.Errorf("%s no está vigente (status %s); el reemplazo debe ser una entrada activa", by, repl.Status)
	}
	if slices.Contains(old.Supersedes, by) {
		return nil, fmt.Errorf("%s ya reemplaza a %s; no pueden reemplazarse mutuamente", id, by)
	}

	// Build both files before writing either, so a failure leaves no half-done change.
	oldFile := filepath.Join(PackagePath(root), filepath.FromSlash(res.OldPath))
	newFile := filepath.Join(PackagePath(root), filepath.FromSlash(res.NewPath))
	oldData, err := os.ReadFile(oldFile)
	if err != nil {
		return nil, err
	}
	newData, err := os.ReadFile(newFile)
	if err != nil {
		return nil, err
	}
	oldOut, _, err := editFrontmatter(oldData, func(m *yaml.Node) error {
		setScalar(m, "status", StatusSuperseded)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", res.OldPath, err)
	}
	if reason = strings.TrimSpace(reason); reason != "" {
		oldOut = appendReason(oldOut, by, reason)
	}
	newOut, _, err := editFrontmatter(newData, func(m *yaml.Node) error {
		appendToList(m, "supersedes", id)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", res.NewPath, err)
	}
	if res.Old, err = checkEdited(oldOut, cfg, res.OldPath); err != nil {
		return nil, err
	}
	if res.New, err = checkEdited(newOut, cfg, res.NewPath); err != nil {
		return nil, err
	}
	if err := os.WriteFile(newFile, newOut, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(oldFile, oldOut, 0o644); err != nil {
		_ = os.WriteFile(newFile, newData, 0o644)
		return nil, err
	}
	res.Changed = true
	return res, nil
}

func lookup(set *EntrySet, id string) (*Entry, error) {
	if e, ok := set.ByID[id]; ok {
		return e, nil
	}
	for _, p := range set.Problems {
		if strings.TrimSuffix(filepath.Base(p.Path), ".md") == id {
			return nil, fmt.Errorf("la entrada %s es inválida; corrígela primero: %w", id, p.Err)
		}
	}
	return nil, fmt.Errorf("%w %s", ErrEntryNotFound, id)
}

// checkEdited parses and validates an edited entry before it is written.
func checkEdited(data []byte, cfg *Config, rel string) (*Entry, error) {
	e, err := ParseEntry(data)
	if err == nil {
		err = e.Validate(cfg, filepath.Base(filepath.Dir(rel)), filepath.Base(rel))
	}
	if err != nil {
		return nil, fmt.Errorf("%s quedaría inválida: %w", rel, err)
	}
	return e, nil
}

// appendReason adds a closing paragraph with why the entry was replaced.
func appendReason(data []byte, by, reason string) []byte {
	text := strings.TrimRight(string(data), "\n")
	reason = strings.Join(strings.Fields(reason), " ")
	return []byte(fmt.Sprintf("%s\n\n**Reemplazada por `%s`.** %s\n", text, by, reason))
}
