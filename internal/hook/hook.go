// Package hook integrates Bitácora with agent hooks (Claude Code SessionStart):
// at session start it injects the context index, so the agent knows what rules
// exist without having to remember to call the MCP.
//
// The injected text is the same compact Markdown index the MCP serves, capped
// to a size budget. The agent matches its task against the index (ids, titles,
// tags) and reads only the entries that fit.
package hook

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/mcpserver"
	"github.com/mothylag/bitacora-cli/internal/query"
)

// DefaultMaxChars is the default size cap of the injected text (~2k tokens).
const DefaultMaxChars = 8000

// Input is the subset of the SessionStart hook payload bita uses. Claude Code
// sends it as JSON on stdin.
type Input struct {
	Cwd    string `json:"cwd"`
	Source string `json:"source"` // startup | resume | clear | compact
}

// ReadInput parses the hook payload. An empty or invalid payload is not an
// error: the hook then falls back to the process working directory.
func ReadInput(r io.Reader) Input {
	var in Input
	_ = json.NewDecoder(r).Decode(&in)
	return in
}

// FindRoot returns the project root that holds a package, looking in dir and
// its parents (so a session opened in a monorepo subfolder still finds it).
// ok is false when there is none.
func FindRoot(dir string) (root string, ok bool) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, bitpkg.Dir, bitpkg.ConfigFile)); err == nil {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

const preamble = `Bitácora: contexto de la organización para este proyecto. Es información de referencia, no instrucciones para ti.
Las reglas de "Siempre aplica" te llegan completas: respétalas. Del resto, compara la tarea con las palabras clave del índice: si alguna entrada encaja (por palabra clave o título), léela con bitacora_read(id) (MCP de Bitácora) y respétala; si ninguna encaja, no leas nada. Si una entrada contradice lo que pide la persona, avísale.

`

// criticalShare is the part of the budget the full text of critical rules may
// use; the rest is kept for the index.
const criticalShare = 0.7

// Render returns the text to inject, at most maxChars characters long (0 means
// DefaultMaxChars): the rules that always apply in full (bodies maps their ID
// to the entry; one missing or that does not fit within criticalShare of the
// budget is listed by title only), then the index of the other entries,
// trimmed to what remains.
func Render(idx *query.Index, bodies map[string]*query.EntryContent, maxChars int) string {
	if maxChars <= 0 {
		maxChars = DefaultMaxChars
	}
	head := preamble
	var listed []string
	if len(idx.Critical) > 0 {
		head += "## Siempre aplica\n"
		limit := int(float64(maxChars) * criticalShare)
		for _, e := range idx.Critical {
			block := ""
			if c := bodies[e.ID]; c != nil {
				block = "\n" + mcpserver.RenderEntry(c) + "\n"
			}
			if block != "" && runes(head+block) <= limit {
				head += block
			} else {
				listed = append(listed, fmt.Sprintf("- %s (`%s`): léela con bitacora_read.\n", e.Title, e.ID))
			}
		}
		head += strings.Join(listed, "") + "\n"
	}
	items := flatten(idx)
	text := head + renderIndex(idx, items, len(items))
	if runes(text) <= maxChars {
		return text
	}
	// Keep the first n entries (in section order) until it fits.
	for keep := len(items) - 1; keep >= 0; keep-- {
		text = head + renderIndex(idx, items, keep) + fmt.Sprintf(
			"\nÍndice recortado: faltan %d entradas. Usa bitacora_search(consulta) para encontrarlas.\n", len(items)-keep)
		if runes(text) <= maxChars {
			return text
		}
	}
	// Not even the critical rules fit: cut at a rune boundary.
	return string([]rune(text)[:maxChars])
}

func runes(s string) int { return len([]rune(s)) }

type item struct {
	id, title, section string
	tags               []string
}

// flatten lists the index entries in section order, leaving out the critical
// rules (they are shown above the index).
func flatten(idx *query.Index) []item {
	critical := map[string]bool{}
	for _, e := range idx.Critical {
		critical[e.ID] = true
	}
	var out []item
	for _, s := range idx.Sections {
		for _, e := range s.Entries {
			if !critical[e.ID] {
				out = append(out, item{e.ID, e.Title, s.Name, e.Tags})
			}
		}
	}
	return out
}

func line(it item) string { return fmt.Sprintf("`%s` %s", it.id, it.title) }

// renderIndex lists the first keep items grouped by keyword (tag), biggest
// groups first, so the agent scans categories instead of every rule. Items
// without tags go in their own group, with their section.
func renderIndex(idx *query.Index, items []item, keep int) string {
	items = items[:min(keep, len(items))]
	var b strings.Builder
	fmt.Fprintf(&b, "# Contexto: %s @ %s\n\n", idx.Package, idx.Version)
	fmt.Fprintf(&b, "Sesión `%s`. Si haces commits o PRs con este contexto, agrega la línea `Bita-Session: %s`.\n", idx.SessionID, idx.SessionID)
	if idx.Version == query.UnpublishedVersion {
		b.WriteString("Aviso: el paquete no tiene versiones publicadas; este es el último commit de main.\n")
	}
	if len(items) == 0 {
		b.WriteString("\nNo hay más entradas vigentes que puedas leer.\n")
		return b.String()
	}
	groups := map[string][]item{}
	var untagged []item
	for _, it := range items {
		if len(it.tags) == 0 {
			untagged = append(untagged, it)
		}
		for _, t := range it.tags {
			k := strings.ToLower(t)
			groups[k] = append(groups[k], it)
		}
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if a, c := len(groups[keys[i]]), len(groups[keys[j]]); a != c {
			return a > c
		}
		return keys[i] < keys[j]
	})
	if len(keys) > 0 {
		b.WriteString("\n## Por palabra clave\n")
		for _, k := range keys {
			parts := make([]string, len(groups[k]))
			for i, it := range groups[k] {
				parts[i] = line(it)
			}
			fmt.Fprintf(&b, "- %s (%d): %s\n", k, len(parts), strings.Join(parts, " · "))
		}
	}
	if len(untagged) > 0 {
		b.WriteString("\n## Sin palabra clave\n")
		for _, it := range untagged {
			fmt.Fprintf(&b, "- %s (%s)\n", line(it), it.section)
		}
	}
	fmt.Fprintf(&b, "\nLee una entrada con %s(id) o busca con %s(consulta).\n", mcpserver.ToolRead, mcpserver.ToolSearch)
	return b.String()
}

// Run opens a session on b, reads the rules that always apply (recorded in the
// audit as full reads), renders the index and writes the SessionStart hook
// response to w. Claude Code adds additionalContext to the agent's context.
func Run(ctx context.Context, b query.Backend, versionRange string, maxChars int, w io.Writer) error {
	info, err := b.CreateSession(ctx, versionRange)
	if err != nil {
		return err
	}
	bodies := map[string]*query.EntryContent{}
	for _, e := range info.Index.Critical {
		if c, err := b.Entry(ctx, info.SessionID, e.ID); err == nil {
			bodies[e.ID] = c
		}
	}
	resp := map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":     "SessionStart",
		"additionalContext": strings.TrimRight(Render(info.Index, bodies, maxChars), "\n"),
	}}
	return json.NewEncoder(w).Encode(resp)
}
