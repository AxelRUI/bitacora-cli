package bitpkg

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Problem is a file that is not a valid entry, or an entry that breaks a
// package rule.
type Problem struct {
	// Path is relative to .bitacora/, with forward slashes.
	Path string
	Err  error
}

func (p Problem) Error() string { return fmt.Sprintf("%s: %v", p.Path, p.Err) }

// EntrySet is the set of entries in the work tree.
type EntrySet struct {
	ByID map[string]*Entry
	// Paths maps an entry ID to its file, relative to .bitacora/.
	Paths    map[string]string
	Problems []Problem
}

// EntryPath returns the path of an entry file relative to .bitacora/, with
// forward slashes (the same form git uses inside the package repo).
func EntryPath(s *Settings, section, id string) string {
	return path.Join(s.ContextSlash(), section, id+".md")
}

// ContextSlash returns ContextDir cleaned and with forward slashes.
func (s *Settings) ContextSlash() string {
	return path.Clean(strings.ReplaceAll(s.ContextDir, `\`, "/"))
}

// SplitEntryPath splits a path relative to .bitacora/ into section and file
// name when it is an entry file (<contextDir>/<section>/<file>.md).
func SplitEntryPath(s *Settings, p string) (section, file string, ok bool) {
	rest, ok := strings.CutPrefix(p, s.ContextSlash()+"/")
	if !ok {
		return "", "", false
	}
	section, file, ok = strings.Cut(rest, "/")
	if !ok || strings.Contains(file, "/") || !strings.HasSuffix(file, ".md") {
		return "", "", false
	}
	return section, file, true
}

// LoadEntries reads and validates every entry file in the work tree: syntax,
// fields, unique IDs and that supersedes points to existing entries.
func LoadEntries(root string, cfg *Config, s *Settings) (*EntrySet, error) {
	set := &EntrySet{ByID: map[string]*Entry{}, Paths: map[string]string{}}
	ctxPath := s.ContextPath(root)
	dirs, err := os.ReadDir(ctxPath)
	if errors.Is(err, os.ErrNotExist) {
		return set, nil
	}
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		section := d.Name()
		files, err := os.ReadDir(filepath.Join(ctxPath, section))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") {
				continue
			}
			rel := path.Join(s.ContextSlash(), section, f.Name())
			if !contains(cfg.Sections, section) {
				set.Problems = append(set.Problems, Problem{rel, fmt.Errorf("carpeta de sección no declarada en %s", ConfigFile)})
				continue
			}
			data, err := os.ReadFile(filepath.Join(ctxPath, section, f.Name()))
			if err != nil {
				return nil, err
			}
			e, err := ParseEntry(data)
			if err == nil {
				err = e.Validate(cfg, section, f.Name())
			}
			if err != nil {
				set.Problems = append(set.Problems, Problem{rel, err})
				continue
			}
			if prev, dup := set.Paths[e.ID]; dup {
				set.Problems = append(set.Problems, Problem{rel, fmt.Errorf("id %s repetido (también en %s)", e.ID, prev)})
				continue
			}
			set.ByID[e.ID] = e
			set.Paths[e.ID] = rel
		}
	}
	ids := make([]string, 0, len(set.ByID))
	for id := range set.ByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e := set.ByID[id]
		for _, target := range e.Supersedes {
			if target == id {
				set.Problems = append(set.Problems, Problem{set.Paths[id], errors.New("una entrada no puede reemplazarse a sí misma")})
			} else if _, ok := set.ByID[target]; !ok {
				set.Problems = append(set.Problems, Problem{set.Paths[id], fmt.Errorf("supersedes apunta a %s, que no existe", target)})
			}
		}
	}
	sort.SliceStable(set.Problems, func(i, j int) bool { return set.Problems[i].Path < set.Problems[j].Path })
	return set, nil
}
