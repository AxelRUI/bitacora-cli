package bitpkg

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Entry statuses.
const (
	StatusActive     = "active"
	StatusSuperseded = "superseded"
	StatusObsolete   = "obsolete"
)

var validStatuses = map[string]bool{StatusActive: true, StatusSuperseded: true, StatusObsolete: true}

// StringList is a YAML list of strings that also accepts a single scalar
// (e.g. `supersedes: tech-01J9X2`).
type StringList []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (l *StringList) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag == "!!null" || n.Value == "" {
			*l = nil
			return nil
		}
		*l = StringList{n.Value}
		return nil
	case yaml.SequenceNode:
		var s []string
		if err := n.Decode(&s); err != nil {
			return err
		}
		*l = s
		return nil
	}
	return fmt.Errorf("línea %d: se esperaba una lista", n.Line)
}

// Entry is one unit of context: a Markdown file with YAML frontmatter.
type Entry struct {
	ID         string     `yaml:"id" json:"id"`
	Section    string     `yaml:"section" json:"section"`
	Status     string     `yaml:"status" json:"status"`
	Layer      string     `yaml:"layer" json:"layer"`
	Supersedes StringList `yaml:"supersedes,omitempty" json:"supersedes,omitempty"`
	Scope      StringList `yaml:"scope,omitempty" json:"scope,omitempty"`
	Tags       StringList `yaml:"tags,omitempty" json:"tags,omitempty"`
	Author     string     `yaml:"author" json:"author"`
	// Critical marks a rule that always applies: it is listed in the session
	// index so agents see it without asking.
	Critical bool `yaml:"critical,omitempty" json:"critical,omitempty"`

	// Title is the first level-1 heading of the body (or the ID if none).
	Title string `yaml:"-" json:"title"`
	// Body is the Markdown after the frontmatter.
	Body string `yaml:"-" json:"body"`
}

// ErrNoFrontmatter means the file does not start with a `---` frontmatter block.
var ErrNoFrontmatter = errors.New("la entrada no tiene frontmatter (debe empezar con ---)")

// ParseEntry parses an entry file. It only checks syntax; use Validate for
// the package rules.
func ParseEntry(data []byte) (*Entry, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // UTF-8 BOM
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return nil, ErrNoFrontmatter
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	var front, body string
	switch {
	case end >= 0:
		front, body = rest[:end], rest[end+len("\n---\n"):]
	case strings.HasSuffix(rest, "\n---"):
		front = strings.TrimSuffix(rest, "\n---")
	default:
		return nil, errors.New("frontmatter sin cerrar (falta la línea ---)")
	}
	var e Entry
	if err := yaml.Unmarshal([]byte(front), &e); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	e.Body = strings.TrimSpace(body)
	e.Title = titleOf(e.Body)
	if e.Title == "" {
		e.Title = e.ID
	}
	return &e, nil
}

func titleOf(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(line[2:])
		}
	}
	return ""
}

// Validate checks the entry against the package config. file is the entry's
// file name (without directory) and dirSection the section folder it is in.
func (e *Entry) Validate(cfg *Config, dirSection, file string) error {
	if e.ID == "" {
		return errors.New("falta id")
	}
	if file != e.ID+".md" {
		return fmt.Errorf("el id %q no coincide con el archivo %q", e.ID, file)
	}
	if e.Section != dirSection {
		return fmt.Errorf("section %q no coincide con la carpeta %q", e.Section, dirSection)
	}
	if !contains(cfg.Sections, e.Section) {
		return fmt.Errorf("sección %q no declarada en %s", e.Section, ConfigFile)
	}
	if !validStatuses[e.Status] {
		return fmt.Errorf("status %q inválido (usa %s, %s u %s)", e.Status, StatusActive, StatusSuperseded, StatusObsolete)
	}
	if !contains(cfg.Layers, e.Layer) {
		return fmt.Errorf("capa %q no declarada en %s", e.Layer, ConfigFile)
	}
	if e.Author == "" {
		return errors.New("falta author")
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
