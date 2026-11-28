package bitpkg

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultContextDir is the folder (relative to .bitacora/) where sections live.
const DefaultContextDir = "context"

// Settings are the tool settings stored in .bitacora/settings.json.
type Settings struct {
	// ContextDir is the sections folder, relative to .bitacora/.
	ContextDir string `json:"contextDir"`
}

// DefaultSettings returns the default settings.
func DefaultSettings() *Settings {
	return &Settings{ContextDir: DefaultContextDir}
}

// Validate checks that ContextDir is a relative path inside .bitacora/.
func (s *Settings) Validate() error {
	d := s.ContextDir
	if strings.TrimSpace(d) == "" {
		return fmt.Errorf("%s: contextDir no puede estar vacío", SettingsFile)
	}
	if filepath.IsAbs(d) || strings.HasPrefix(d, "/") || strings.HasPrefix(d, `\`) {
		return fmt.Errorf("%s: contextDir %q debe ser relativo a %s/", SettingsFile, d, Dir)
	}
	clean := filepath.Clean(d)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s: contextDir %q debe quedar dentro de %s/", SettingsFile, d, Dir)
	}
	return nil
}

// ContextPath returns the absolute path of the sections folder.
func (s *Settings) ContextPath(root string) string {
	return filepath.Join(root, Dir, filepath.Clean(s.ContextDir))
}

// SettingsPath returns the path of settings.json for the project at root.
func SettingsPath(root string) string { return filepath.Join(root, Dir, SettingsFile) }

// LoadSettings reads and validates .bitacora/settings.json. If the file does
// not exist, the returned error satisfies errors.Is(err, os.ErrNotExist).
// Missing fields take their default value.
func LoadSettings(root string) (*Settings, error) {
	data, err := os.ReadFile(SettingsPath(root))
	if err != nil {
		return nil, err
	}
	s := DefaultSettings()
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("%s: %w", SettingsFile, err)
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

// SaveSettings writes .bitacora/settings.json.
func SaveSettings(root string, s *Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(SettingsPath(root), append(data, '\n'))
}
