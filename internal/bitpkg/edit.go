package bitpkg

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// --- new entry --------------------------------------------------------------

// ErrUnknownSection means a section is not declared in config.yml.
var ErrUnknownSection = errors.New("sección no declarada")

// NewEntryOptions are the values of a new entry; empty fields take defaults.
type NewEntryOptions struct {
	Section string
	// Layer defaults to the most restrictive one (the last in config.yml).
	Layer string
	// Title defaults to a placeholder to replace.
	Title  string
	Author string
	Now    time.Time
}

// NewEntryTitle is the placeholder title of an entry created without one.
const NewEntryTitle = "Título corto y afirmativo"

// CreateEntry writes a new entry file from the template, with a generated ID,
// and returns its ID and absolute path. The entry is valid as written.
func CreateEntry(root string, cfg *Config, s *Settings, o NewEntryOptions) (id, path string, err error) {
	if !contains(cfg.Sections, o.Section) {
		return "", "", fmt.Errorf("%w: %q (secciones: %s)", ErrUnknownSection, o.Section, strings.Join(cfg.Sections, ", "))
	}
	if o.Layer == "" {
		o.Layer = cfg.Layers[len(cfg.Layers)-1]
	} else if !contains(cfg.Layers, o.Layer) {
		return "", "", fmt.Errorf("capa %q no declarada en %s (capas: %s)", o.Layer, ConfigFile, strings.Join(cfg.Layers, ", "))
	}
	if strings.TrimSpace(o.Author) == "" {
		return "", "", errors.New("falta el autor de la entrada")
	}
	title := strings.TrimSpace(o.Title)
	if title == "" {
		title = NewEntryTitle
	}
	if strings.ContainsAny(title, "\r\n") {
		return "", "", errors.New("el título debe ocupar una sola línea")
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	dir := filepath.Join(s.ContextPath(root), o.Section)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	for range 5 {
		if id, err = NewID(o.Section, o.Now); err != nil {
			return "", "", err
		}
		path = filepath.Join(dir, id+".md")
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		_, werr := f.Write(entryTemplate(id, o.Section, o.Layer, o.Author, title))
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			os.Remove(path)
			return "", "", werr
		}
		return id, path, nil
	}
	return "", "", errors.New("no se pudo generar un id único para la entrada")
}

func entryTemplate(id, section, layer, author, title string) []byte {
	front, _ := yaml.Marshal(map[string]string{"author": author}) // quotes it if needed
	return []byte(fmt.Sprintf(`---
id: %s
section: %s
status: %s
layer: %s
supersedes: []
scope: []
tags: []
%s---
# %s

**Contexto.** Por qué existe esta entrada: el problema o la situación.

**Contenido.** La regla, decisión, estructura o convención, en concreto.

**Consecuencias.** Qué implica para quien escribe código (qué hacer y qué no).

**Referencias.** Archivos, funciones o enlaces que la respaldan.
`, id, section, StatusActive, layer, front, title))
}

// --- frontmatter edits ------------------------------------------------------

// splitFrontmatter returns the frontmatter text and the rest of the file
// (starting right after the closing ---).
func splitFrontmatter(data []byte) (front, rest string, err error) {
	text := strings.ReplaceAll(string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return "", "", ErrNoFrontmatter
	}
	body := text[len("---\n"):]
	if end := strings.Index(body, "\n---\n"); end >= 0 {
		return body[:end+1], body[end+len("\n---\n"):], nil
	}
	if strings.HasSuffix(body, "\n---") {
		return strings.TrimSuffix(body, "---"), "", nil
	}
	return "", "", errors.New("frontmatter sin cerrar (falta la línea ---)")
}

// editFrontmatter applies edit to the frontmatter mapping and returns the
// file with the rest of its content untouched. Key order and list styles are
// kept.
func editFrontmatter(data []byte, edit func(m *yaml.Node) error) ([]byte, string, error) {
	front, rest, err := splitFrontmatter(data)
	if err != nil {
		return nil, "", err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(front), &doc); err != nil {
		return nil, "", fmt.Errorf("frontmatter: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, "", errors.New("frontmatter: se esperaba un mapa de campos")
	}
	if err := edit(doc.Content[0]); err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, "", err
	}
	enc.Close()
	return []byte("---\n" + buf.String() + "---\n" + rest), rest, nil
}

// field returns the value node of key in mapping m, or nil.
func field(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// setScalar sets key to a plain string value, adding it at the end if missing.
func setScalar(m *yaml.Node, key, value string) {
	if v := field(m, key); v != nil {
		*v = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
		return
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
}

// appendToList adds value to the list at key (creating it, or turning a
// scalar into a list) unless it is already there.
func appendToList(m *yaml.Node, key, value string) {
	item := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	v := field(m, key)
	switch {
	case v == nil:
		m.Content = append(m.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{item}})
	case v.Kind == yaml.SequenceNode:
		for _, c := range v.Content {
			if c.Value == value {
				return
			}
		}
		v.Content = append(v.Content, item)
	case v.Kind == yaml.ScalarNode && (v.Tag == "!!null" || v.Value == ""):
		*v = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{item}}
	case v.Kind == yaml.ScalarNode:
		if v.Value == value {
			return
		}
		old := *v
		*v = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{&old, item}}
	}
}
