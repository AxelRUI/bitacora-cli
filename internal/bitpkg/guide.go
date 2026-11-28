package bitpkg

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

// GuideFile is the guide for coding agents (LLMs), stored in .bitacora/. It
// explains how to read and fill the package's sections.
const GuideFile = "AGENTS.md"

//go:embed guide.md.tmpl
var guideTmpl string

var guideTemplate = template.Must(template.New(GuideFile).Parse(guideTmpl))

// sectionInfo holds the guide's description and ID prefix for a known section.
type sectionInfo struct {
	Prefix      string
	Description string
}

var knownSections = map[string]sectionInfo{
	"logica-negocio":      {"bus", "Reglas del dominio: entidades, estados, validaciones, cálculos y flujos que el sistema debe cumplir."},
	"decisiones-tecnicas": {"tech", "Elecciones técnicas y su porqué: lenguaje, frameworks, librerías, almacenamiento, pruebas, despliegue."},
	"arquitectura":        {"arch", "Estructura del sistema: componentes, responsabilidades, dependencias, integraciones y flujo de datos."},
	"convenciones":        {"conv", "Cómo se escribe el código aquí: estructura, nombrado, errores, logging, pruebas, commits."},
}

type guideSection struct {
	Name        string
	Prefix      string
	Description string
}

type guideData struct {
	Name           string
	ContextDir     string
	Sections       []guideSection
	ExtraSections  []string
	Layers         []string
	DefaultLayer   string
	ExampleID      string
	ExampleSection string
}

// GuidePath returns the path of the agents guide for the project at root.
func GuidePath(root string) string { return filepath.Join(root, Dir, GuideFile) }

// RenderGuide builds the agents guide for the given config and settings.
func RenderGuide(cfg *Config, s *Settings) ([]byte, error) {
	d := guideData{
		Name:       cfg.Name,
		ContextDir: filepath.ToSlash(filepath.Join(Dir, filepath.Clean(s.ContextDir))),
		Layers:     cfg.Layers,
		// Layers are listed from most to least public; the last is the most restrictive.
		DefaultLayer: cfg.Layers[len(cfg.Layers)-1],
	}
	for _, name := range cfg.Sections {
		info, ok := knownSections[name]
		if !ok {
			info = sectionInfo{Prefix: sectionPrefix(name), Description: "Sección propia del paquete; define su alcance con el equipo."}
			d.ExtraSections = append(d.ExtraSections, name)
		}
		d.Sections = append(d.Sections, guideSection{Name: name, Prefix: info.Prefix, Description: info.Description})
	}
	d.ExampleSection = d.Sections[0].Name
	d.ExampleID = d.Sections[0].Prefix + "-01JD8K3Q7ZB4M2N6P9R5S1T0VW"

	var buf bytes.Buffer
	if err := guideTemplate.Execute(&buf, d); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// sectionPrefix derives an ID prefix for a section without a known one: the
// first letters of the slug, without hyphens, up to 4 characters.
func sectionPrefix(name string) string {
	p := strings.ReplaceAll(name, "-", "")
	if len(p) > 4 {
		p = p[:4]
	}
	return p
}

// ContextIsEmpty reports whether no section contains entries yet (only
// placeholders such as .gitkeep).
func ContextIsEmpty(root string, cfg *Config, s *Settings) (bool, error) {
	ctx := s.ContextPath(root)
	for _, section := range cfg.Sections {
		entries, err := os.ReadDir(filepath.Join(ctx, section))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false, err
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".md") {
				return false, nil
			}
		}
	}
	return true, nil
}

// metaFiles are root files that do not count as project code.
var metaFiles = map[string]bool{".gitignore": true, ".gitattributes": true, ".gitmodules": true}

// projectFiles filters the repo's files down to the project's own (outside
// .bitacora/ and excluding git metadata files).
func projectFiles(files []string) []string {
	var out []string
	for _, f := range files {
		if f == Dir || strings.HasPrefix(f, Dir+"/") || metaFiles[f] {
			continue
		}
		out = append(out, f)
	}
	return out
}

// SectionDescription returns a short description of what goes in a section,
// for indexes and guides.
func SectionDescription(name string) string {
	if info, ok := knownSections[name]; ok {
		return info.Description
	}
	return "Sección propia del paquete."
}
