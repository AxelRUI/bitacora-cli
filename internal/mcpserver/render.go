package mcpserver

import (
	"fmt"
	"strings"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/query"
)

// Renderers turn query results into compact Markdown for agents.

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func versionLine(pkg, version, commit string) string {
	return fmt.Sprintf("%s @ %s (commit %s)", pkg, version, shortSHA(commit))
}

// RenderIndex renders the session index.
func RenderIndex(idx *query.Index) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Contexto: %s\n\n", versionLine(idx.Package, idx.Version, idx.Commit))
	fmt.Fprintf(&b, "Sesión `%s`. Si haces commits o PRs con este contexto, agrega la línea `Bita-Session: %s`.\n", idx.SessionID, idx.SessionID)
	if idx.Version == query.UnpublishedVersion {
		b.WriteString("Aviso: el paquete no tiene versiones publicadas; este es el último commit de main.\n")
	}
	if len(idx.Critical) > 0 {
		b.WriteString("\n## Siempre aplica\n\n")
		for _, e := range idx.Critical {
			fmt.Fprintf(&b, "- %s (`%s`)\n", e.Title, e.ID)
		}
	}
	b.WriteString("\n## Secciones\n")
	total := 0
	for _, s := range idx.Sections {
		fmt.Fprintf(&b, "\n### %s (%d)\n%s\n", s.Name, len(s.Entries), s.Description)
		for _, e := range s.Entries {
			fmt.Fprintf(&b, "- `%s` %s", e.ID, e.Title)
			if len(e.Tags) > 0 {
				fmt.Fprintf(&b, " [%s]", strings.Join(e.Tags, ", "))
			}
			b.WriteString("\n")
		}
		total += len(s.Entries)
	}
	if total == 0 {
		b.WriteString("\nEl paquete aún no tiene entradas vigentes que puedas leer.\n")
	} else {
		fmt.Fprintf(&b, "\nLee una entrada con %s(id) o una sección completa con %s(section).\n", ToolRead, ToolRead)
	}
	return b.String()
}

func writeEntry(b *strings.Builder, e *bitpkg.Entry) {
	meta := []string{"id: " + e.ID, "sección: " + e.Section, "estado: " + e.Status}
	if len(e.Scope) > 0 {
		meta = append(meta, "scope: "+strings.Join(e.Scope, ", "))
	}
	if len(e.Tags) > 0 {
		meta = append(meta, "tags: "+strings.Join(e.Tags, ", "))
	}
	if len(e.Supersedes) > 0 {
		meta = append(meta, "reemplaza a: "+strings.Join(e.Supersedes, ", "))
	}
	fmt.Fprintf(b, "<!-- %s -->\n%s\n", strings.Join(meta, " · "), e.Body)
}

// RenderEntry renders one entry with its replacement chain.
func RenderEntry(c *query.EntryContent) string {
	var b strings.Builder
	if c.Entry.Status != bitpkg.StatusActive {
		fmt.Fprintf(&b, "Aviso: esta entrada NO está vigente (estado %s).", c.Entry.Status)
		if len(c.SupersededBy) > 0 {
			fmt.Fprintf(&b, " La reemplaza: %s.", strings.Join(c.SupersededBy, ", "))
		}
		b.WriteString("\n\n")
	}
	writeEntry(&b, c.Entry)
	return b.String()
}

// RenderSection renders the active entries of a section.
func RenderSection(s *query.SectionContent) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Sección %s (%d entradas vigentes)\n%s\n", s.Name, len(s.Entries), s.Description)
	for _, e := range s.Entries {
		b.WriteString("\n---\n\n")
		writeEntry(&b, e)
	}
	return b.String()
}

// RenderSearch renders search hits.
func RenderSearch(r *query.SearchResults) string {
	if len(r.Hits) == 0 {
		return fmt.Sprintf("Sin resultados para %q. Revisa %s para ver qué existe.", r.Query, ToolIndex)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d resultado(s) para %q:\n", len(r.Hits), r.Query)
	for _, h := range r.Hits {
		fmt.Fprintf(&b, "\n- `%s` (%s", h.ID, h.Section)
		if h.Status != bitpkg.StatusActive {
			fmt.Fprintf(&b, ", %s", h.Status)
		}
		fmt.Fprintf(&b, ") %s\n", h.Title)
		if h.Snippet != "" {
			fmt.Fprintf(&b, "  > %s\n", h.Snippet)
		}
	}
	fmt.Fprintf(&b, "\nLee el detalle con %s(id).\n", ToolRead)
	return b.String()
}
