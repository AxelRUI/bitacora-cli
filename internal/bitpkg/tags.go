package bitpkg

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// AddTags adds tags to the entry id in the work tree and returns the ones
// actually added (tags it already has, compared ignoring case, are skipped).
// It is a local edit: nothing is proposed until bita propose. The file is
// validated before it is written, and key order and list styles are kept.
func AddTags(root string, cfg *Config, s *Settings, id string, tags []string) ([]string, error) {
	set, err := LoadEntries(root, cfg, s)
	if err != nil {
		return nil, err
	}
	e, err := lookup(set, id)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, t := range e.Tags {
		have[strings.ToLower(t)] = true
	}
	var added []string
	for _, t := range tags {
		if t = strings.TrimSpace(t); t != "" && !have[strings.ToLower(t)] {
			have[strings.ToLower(t)] = true
			added = append(added, t)
		}
	}
	if len(added) == 0 {
		return nil, nil
	}
	file := filepath.Join(PackagePath(root), filepath.FromSlash(set.Paths[id]))
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	out, _, err := editFrontmatter(data, func(m *yaml.Node) error {
		for _, t := range added {
			appendToList(m, "tags", t)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", set.Paths[id], err)
	}
	if _, err := checkEdited(out, cfg, set.Paths[id]); err != nil {
		return nil, err
	}
	if err := os.WriteFile(file, out, 0o644); err != nil {
		return nil, err
	}
	slices.Sort(added)
	return added, nil
}
