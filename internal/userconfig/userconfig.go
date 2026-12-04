// Package userconfig is the personal configuration of whoever runs bita: it
// lives outside the package, so preferences like the model or the path of a
// local script never travel with the team's .bitacora/settings.json.
package userconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PathEnv overrides the location of the config file.
const PathEnv = "BITA_CONFIG"

// Config is the personal configuration. Add keys to Keys when adding fields.
type Config struct {
	// Editor is the argv used by bita open ("system" and "obsidian" are special).
	Editor []string `json:"editor,omitempty"`
	Tags   struct {
		Model   string   `json:"model,omitempty"`
		Command []string `json:"command,omitempty"`
	} `json:"tags"`
}

// Keys lists the keys `bita config` accepts, with what each one does.
var Keys = []struct{ Name, Help string }{
	{"editor", "editor con el que bita open abre las entradas (o: bita editor set)"},
	{"tags.model", "modelo para bita tags suggest (API, o BITA_TAGS_MODEL para tags.command)"},
	{"tags.command", "programa externo para bita tags suggest (sustituye a review.tagsCommand)"},
}

// Path returns the config file location.
func Path() (string, error) {
	if p := os.Getenv(PathEnv); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "bita", "config.json"), nil
}

// Load reads the config; a missing file is an empty config.
func Load() (*Config, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s no es JSON válido: %w", p, err)
	}
	return &c, nil
}

// Save writes the config.
func (c *Config) Save() error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(data, '\n'), 0o644)
}

func unknown(key string) error {
	names := make([]string, len(Keys))
	for i, k := range Keys {
		names[i] = k.Name
	}
	return fmt.Errorf("clave desconocida %q (claves: %s)", key, strings.Join(names, ", "))
}

// Get returns the value of key ("" when unset).
func (c *Config) Get(key string) (string, error) {
	switch key {
	case "editor":
		return strings.Join(c.Editor, " "), nil
	case "tags.model":
		return c.Tags.Model, nil
	case "tags.command":
		return strings.Join(c.Tags.Command, " "), nil
	}
	return "", unknown(key)
}

// Set stores values under key: one value, except tags.command (the whole argv).
func (c *Config) Set(key string, values []string) error {
	if len(values) == 0 || strings.TrimSpace(values[0]) == "" {
		return errors.New("falta el valor (usa unset para quitarlo)")
	}
	switch key {
	case "tags.model":
		if len(values) != 1 {
			return errors.New("tags.model lleva un solo valor")
		}
		c.Tags.Model = values[0]
	case "tags.command":
		c.Tags.Command = values
	case "editor":
		c.Editor = values
	default:
		return unknown(key)
	}
	return nil
}

// Unset clears key.
func (c *Config) Unset(key string) error {
	switch key {
	case "tags.model":
		c.Tags.Model = ""
	case "tags.command":
		c.Tags.Command = nil
	case "editor":
		c.Editor = nil
	default:
		return unknown(key)
	}
	return nil
}
