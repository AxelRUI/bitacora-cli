// Package bitpkg models a Bitácora context package: its config, its tool
// settings and its on-disk layout under .bitacora/.
package bitpkg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// Dir is the directory inside the project where everything Bitácora lives.
	Dir = ".bitacora"
	// ConfigFile defines the package (name, sections, layers).
	ConfigFile = "config.yml"
	// SettingsFile holds tool settings (e.g. where the sections live).
	SettingsFile = "settings.json"

	// ConfigSchema is the current config.yml format version.
	ConfigSchema = 1
)

var (
	// DefaultSections are the minimum sections of a new package.
	DefaultSections = []string{"logica-negocio", "decisiones-tecnicas", "arquitectura", "convenciones"}
	// DefaultLayers are the visibility layers of a new package.
	DefaultLayers = []string{"publica", "socios", "interna"}
)

// Config is the package definition stored in .bitacora/config.yml.
type Config struct {
	Schema   int      `yaml:"schema"`
	Name     string   `yaml:"name"`
	Sections []string `yaml:"sections,flow"`
	Layers   []string `yaml:"layers,flow"`
	// Owners maps a section to the emails (git user.email) of the people who
	// approve proposals that touch it. The key AdminOwners ("*") names package
	// administrators: they can approve any change, including files outside
	// the sections (config.yml, AGENTS.md...).
	Owners map[string][]string `yaml:"owners,omitempty"`
}

// AdminOwners is the Owners key for package administrators.
const AdminOwners = "*"

// Approvers returns who may approve changes to section ("" means files
// outside the sections): its owners plus the package administrators. An
// empty result means nobody was designated, so anyone may approve.
func (c *Config) Approvers(section string) []string {
	var out []string
	seen := map[string]bool{}
	keys := []string{AdminOwners}
	if section != "" {
		keys = []string{section, AdminOwners}
	}
	for _, k := range keys {
		for _, e := range c.Owners[k] {
			if key := strings.ToLower(e); !seen[key] {
				seen[key] = true
				out = append(out, e)
			}
		}
	}
	return out
}

// NewConfig returns a config with the default sections and layers.
func NewConfig(name string) *Config {
	return &Config{
		Schema:   ConfigSchema,
		Name:     name,
		Sections: append([]string(nil), DefaultSections...),
		Layers:   append([]string(nil), DefaultLayers...),
	}
}

var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidateSlug checks that s is a lowercase, hyphen-separated identifier.
// kind names the value in the user-facing error message.
func ValidateSlug(kind, s string) error {
	if !slugRe.MatchString(s) {
		return fmt.Errorf("%s %q inválido: usa minúsculas, números y guiones (ej. pagos, servicio-ordenes)", kind, s)
	}
	return nil
}

// ValidateName checks that the package name is valid.
func ValidateName(name string) error { return ValidateSlug("nombre de paquete", name) }

// Validate checks the whole config.
func (c *Config) Validate() error {
	if c.Schema != ConfigSchema {
		return fmt.Errorf("%s: schema %d no soportado (se esperaba %d)", ConfigFile, c.Schema, ConfigSchema)
	}
	if err := ValidateName(c.Name); err != nil {
		return err
	}
	if err := validateList("sección", c.Sections); err != nil {
		return err
	}
	if err := validateList("capa", c.Layers); err != nil {
		return err
	}
	return c.validateOwners()
}

func (c *Config) validateOwners() error {
	for key, emails := range c.Owners {
		if key != AdminOwners && !contains(c.Sections, key) {
			return fmt.Errorf("%s: owners: sección %q no declarada (usa una sección o %q para administradores)", ConfigFile, key, AdminOwners)
		}
		if len(emails) == 0 {
			return fmt.Errorf("%s: owners: %q no tiene responsables", ConfigFile, key)
		}
		for _, e := range emails {
			if !strings.Contains(e, "@") || strings.ContainsAny(e, " \t") {
				return fmt.Errorf("%s: owners: %q no es un correo válido", ConfigFile, e)
			}
		}
	}
	return nil
}

func validateList(kind string, items []string) error {
	if len(items) == 0 {
		return fmt.Errorf("%s: se requiere al menos una %s", ConfigFile, kind)
	}
	seen := map[string]bool{}
	for _, it := range items {
		if err := ValidateSlug(kind, it); err != nil {
			return err
		}
		if seen[it] {
			return fmt.Errorf("%s: %s %q repetida", ConfigFile, kind, it)
		}
		seen[it] = true
	}
	return nil
}

// ConfigPath returns the path of config.yml for the project at root.
func ConfigPath(root string) string { return filepath.Join(root, Dir, ConfigFile) }

// LoadConfig reads and validates .bitacora/config.yml. If the file does not
// exist, the returned error satisfies errors.Is(err, os.ErrNotExist).
func LoadConfig(root string) (*Config, error) {
	data, err := os.ReadFile(ConfigPath(root))
	if err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", ConfigFile, err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// SaveConfig writes .bitacora/config.yml.
func SaveConfig(root string, c *Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return writeFile(ConfigPath(root), data)
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}
