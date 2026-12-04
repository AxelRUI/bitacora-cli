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
	// Review configures the semantic review of bita check. It is shared with
	// the team through the package repo, so it never holds credentials.
	Review *ReviewSettings `json:"review,omitempty"`
}

// Semantic review providers.
const (
	// ReviewClaude uses the Claude API (credentials from ANTHROPIC_API_KEY or
	// an `ant auth login` profile). It is the default.
	ReviewClaude = "claude"
	// ReviewCommand runs an external command that speaks JSON over stdin/stdout.
	ReviewCommand = "command"
	// ReviewNone disables the semantic review.
	ReviewNone = "none"
)

// Confidence levels of semantic findings, highest first.
var ConfidenceLevels = []string{"alta", "media", "baja"}

var reviewEfforts = map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}

// ReviewSettings configure the semantic review. Empty fields take defaults.
type ReviewSettings struct {
	// Provider is claude (default), command or none.
	Provider string `json:"provider,omitempty"`
	// Model and Effort apply to the claude provider.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// Command is the program and arguments of the command provider.
	Command []string `json:"command,omitempty"`
	// TagsCommand is the program and arguments that suggest tags (bita tags
	// suggest). When set it is used instead of the Claude API, whatever the
	// provider (except none); it has its own protocol, so it is separate from
	// Command.
	TagsCommand []string `json:"tagsCommand,omitempty"`
	// MinConfidence hides findings below it: alta, media (default) or baja.
	MinConfidence string `json:"minConfidence,omitempty"`
	// MaxRelated caps the related entries compared with each changed entry.
	MaxRelated int `json:"maxRelated,omitempty"`
}

// Validate checks the review settings.
func (r *ReviewSettings) Validate() error {
	switch r.Provider {
	case "", ReviewClaude, ReviewNone:
	case ReviewCommand:
		if len(r.TagsCommand) == 0 && (len(r.Command) == 0 || strings.TrimSpace(r.Command[0]) == "") {
			return fmt.Errorf("%s: review.command es obligatorio con provider %q", SettingsFile, ReviewCommand)
		}
	default:
		return fmt.Errorf("%s: review.provider %q inválido (usa %s, %s o %s)", SettingsFile, r.Provider, ReviewClaude, ReviewCommand, ReviewNone)
	}
	if len(r.TagsCommand) > 0 && strings.TrimSpace(r.TagsCommand[0]) == "" {
		return fmt.Errorf("%s: review.tagsCommand no puede empezar vacío", SettingsFile)
	}
	if r.Effort != "" && !reviewEfforts[r.Effort] {
		return fmt.Errorf("%s: review.effort %q inválido (usa low, medium, high, xhigh o max)", SettingsFile, r.Effort)
	}
	if r.MinConfidence != "" && !contains(ConfidenceLevels, r.MinConfidence) {
		return fmt.Errorf("%s: review.minConfidence %q inválido (usa %s)", SettingsFile, r.MinConfidence, strings.Join(ConfidenceLevels, ", "))
	}
	if r.MaxRelated < 0 {
		return fmt.Errorf("%s: review.maxRelated no puede ser negativo", SettingsFile)
	}
	return nil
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
	if s.Review != nil {
		return s.Review.Validate()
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
