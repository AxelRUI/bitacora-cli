package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/tagging"
	"github.com/mothylag/bitacora-cli/internal/userconfig"
)

func newTagsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tags",
		Short: "Palabras clave (tags) de las entradas",
	}
	cmd.AddCommand(newTagsSuggestCmd())
	return cmd
}

func newTagsSuggestCmd() *cobra.Command {
	var all, apply bool
	cmd := &cobra.Command{
		Use:   "suggest",
		Short: "Sugiere palabras clave para las entradas (con --apply las escribe)",
		Long: `Propone de 1 a 4 tags por entrada vigente, reutilizando los que el paquete ya
usa para no partir un mismo tema en varios nombres. Los tags son el índice por
el que los agentes deciden qué entradas leer.

Por defecto revisa solo las entradas sin tags; con --all, todas (y añade, sin
quitar los que ya tienen).

Sin --apply solo muestra las sugerencias. Con --apply las escribe en el
frontmatter de las entradas como cambio local: sigue siendo una edición que
revisas con git/bita status y envías con bita propose; nada se publica hasta
bita approve.

Envía el título y el texto de las entradas a un proveedor. Por defecto, la API
de Claude (credenciales de ANTHROPIC_API_KEY o ant auth login); o, con
review.tagsCommand en settings.json, un programa externo (por ejemplo la CLI
claude con tu login de Claude Code: examples/tags-with-claude-code.ps1). Con
review.provider "none" no hace nada.`,
		Example: "  bita tags suggest\n  bita tags suggest --apply\n  bita tags suggest --all",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			out, err := runTagsSuggest(ctx, dir, all, apply, nil, cmd.ErrOrStderr())
			return printResult(cmd, out, err)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "revisa todas las entradas vigentes, no solo las que no tienen tags")
	cmd.Flags().BoolVar(&apply, "apply", false, "escribe las sugerencias en las entradas (cambio local)")
	return cmd
}

// runTagsSuggest suggests (and with apply, writes) tags. tagger overrides the
// one configured in settings.json (tests). Progress notes go to notes.
func runTagsSuggest(ctx context.Context, dir string, all, apply bool, tagger tagging.Tagger, notes io.Writer) (string, error) {
	cfg, err := bitpkg.LoadConfig(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("no hay un paquete de Bitácora en %s; ejecuta bita init", dir)
	}
	if err != nil {
		return "", err
	}
	settings, err := bitpkg.LoadSettings(dir)
	if errors.Is(err, os.ErrNotExist) {
		settings, err = bitpkg.DefaultSettings(), nil
	}
	if err != nil {
		return "", err
	}
	set, err := bitpkg.LoadEntries(dir, cfg, settings)
	if err != nil {
		return "", err
	}
	pending := tagging.Pending(set, all)
	if len(pending) == 0 {
		if all {
			return "No hay entradas vigentes.", nil
		}
		return "Todas las entradas vigentes ya tienen tags (usa --all para revisarlas de nuevo).", nil
	}
	if tagger == nil {
		user, err := userconfig.Load()
		if err != nil {
			return "", err
		}
		var reason string
		if tagger, reason = tagging.FromUser(settings.Review, user); tagger == nil {
			return "", fmt.Errorf("%w: %s", tagging.ErrUnavailable, reason)
		}
	}
	vocab := tagging.Vocabulary(set)
	fmt.Fprintf(notes, "Enviando %d entrada(s) a %s para sugerir tags…\n", len(pending), tagger.Name())
	got, err := tagger.Suggest(ctx, pending, vocab)
	if err != nil {
		return "", err
	}
	if len(got) == 0 {
		return "", fmt.Errorf("%s no devolvió ninguna sugerencia (¿respuesta vacía?)", tagger.Name())
	}
	suggestions := tagging.Sanitize(pending, got)
	if len(suggestions) == 0 {
		return "Las sugerencias no añaden tags: las entradas ya tienen los que se propusieron.", nil
	}

	known := map[string]bool{}
	for _, v := range vocab {
		known[v.Tag] = true
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Sugerencias para %d entrada(s):\n\n", len(suggestions))
	for _, s := range suggestions {
		e := set.ByID[s.Entry]
		fmt.Fprintf(&b, "  %s  %s\n    ", s.Entry, e.Title)
		for i, t := range s.Tags {
			if i > 0 {
				b.WriteString(" · ")
			}
			if known[t] {
				fmt.Fprintf(&b, "+ %s", t)
			} else {
				fmt.Fprintf(&b, "+ %s (nuevo)", t)
			}
		}
		b.WriteString("\n")
	}
	if !apply {
		b.WriteString("\nNo se cambió nada. Con bita tags suggest --apply se escriben como cambio local.")
		return b.String(), nil
	}
	changed := 0
	for _, s := range suggestions {
		added, err := bitpkg.AddTags(dir, cfg, settings, s.Entry, s.Tags)
		if err != nil {
			return b.String(), fmt.Errorf("%s: %w", s.Entry, err)
		}
		if len(added) > 0 {
			changed++
		}
	}
	fmt.Fprintf(&b, "\n✔ Tags escritos en %d entrada(s) (cambio local). Revísalos y envíalos con: bita propose -m \"...\"", changed)
	return b.String(), nil
}
