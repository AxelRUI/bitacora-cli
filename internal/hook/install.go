package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Command is the hook command `bita hook install` registers by default.
const Command = "bita hook session-start"

// Install registers the SessionStart hook in <root>/.claude/settings.json,
// keeping everything else in the file. It reports whether the file changed
// (false when the hook was already there).
//
// shortcut: re-encodes the file, so key order and formatting are normalized;
// comments are not allowed in Claude Code's settings.json anyway.
func Install(root, command string) (changed bool, path string, err error) {
	path = filepath.Join(root, ".claude", "settings.json")
	settings := map[string]any{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &settings); err != nil {
			return false, path, fmt.Errorf("%s no es JSON válido: %w", path, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return false, path, err
	}

	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	groups, _ := hooks["SessionStart"].([]any)
	for _, g := range groups {
		if strings.Contains(fmt.Sprint(g), "hook session-start") {
			return false, path, nil
		}
	}
	hooks["SessionStart"] = append(groups, map[string]any{
		"hooks": []any{map[string]any{"type": "command", "command": command}},
	})
	settings["hooks"] = hooks

	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, path, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, path, err
	}
	return true, path, os.WriteFile(path, append(out, '\n'), 0o644)
}
