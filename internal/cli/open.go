package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/editor"
	"github.com/mothylag/bitacora-cli/internal/userconfig"
)

const listPageSize = 10

// listedEntry is an entry with the file that holds it.
type listedEntry struct {
	*bitpkg.Entry
	File string
}

func (e listedEntry) label() string {
	crit := ""
	if e.Critical {
		crit = " ★"
	}
	return fmt.Sprintf("[%s] %s%s  (%s)", e.Section, e.Title, crit, e.ID)
}

// loadListed returns the package's entries ordered by section and title: only
// the active ones unless all.
func loadListed(dir string, all bool) ([]listedEntry, error) {
	cfg, err := bitpkg.LoadConfig(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no hay un paquete de Bitácora en %s; ejecuta bita init", dir)
	}
	if err != nil {
		return nil, err
	}
	settings, err := bitpkg.LoadSettings(dir)
	if errors.Is(err, os.ErrNotExist) {
		settings, err = bitpkg.DefaultSettings(), nil
	}
	if err != nil {
		return nil, err
	}
	set, err := bitpkg.LoadEntries(dir, cfg, settings)
	if err != nil {
		return nil, err
	}
	var out []listedEntry
	for id, e := range set.ByID {
		if all || e.Status == bitpkg.StatusActive {
			out = append(out, listedEntry{e, bitpkg.PackagePath(dir) + "/" + set.Paths[id]})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Section != out[j].Section {
			return out[i].Section < out[j].Section
		}
		return out[i].Title < out[j].Title
	})
	return out, nil
}

// findListed resolves an exact ID or a unique ID prefix.
func findListed(list []listedEntry, id string) (listedEntry, error) {
	var hits []listedEntry
	for _, e := range list {
		if e.ID == id {
			return e, nil
		}
		if strings.HasPrefix(e.ID, id) {
			hits = append(hits, e)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	if len(hits) > 1 {
		return listedEntry{}, fmt.Errorf("%q coincide con %d entradas; escribe más del id", id, len(hits))
	}
	return listedEntry{}, fmt.Errorf("no existe la entrada %q (usa bita list)", id)
}

func interactive() bool { return isTerminal(os.Stdin) && isTerminal(os.Stdout) }

// pickEditor asks which of the detected editors to use and remembers it.
func pickEditor(c *userconfig.Config) error {
	if !interactive() {
		return errors.New("no hay editor configurado; elige uno con bita editor set <code|obsidian|system|comando>")
	}
	cands := editor.Detect()
	labels := make([]string, len(cands))
	for i, c := range cands {
		labels[i] = c.Label
	}
	labels = append(labels, "Otro (escribir el comando)…")
	i, err := selectItem(os.Stdin, os.Stdout, "¿Con qué editor abro las entradas?", labels, listPageSize)
	if err != nil {
		return err
	}
	if i < len(cands) {
		c.Editor = cands[i].Argv
		return c.Save()
	}
	fmt.Fprint(os.Stdout, "Comando (con sus argumentos si hacen falta, p. ej. notepad): ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if c.Editor = strings.Fields(line); len(c.Editor) == 0 {
		return errCancelled
	}
	return c.Save()
}

// openEntry opens e in the configured editor, asking for one the first time.
func openEntry(cmd *cobra.Command, e listedEntry) error {
	c, err := userconfig.Load()
	if err != nil {
		return err
	}
	if len(c.Editor) == 0 {
		if err := pickEditor(c); err != nil {
			return err
		}
	}
	if err := editor.Open(c.Editor, e.File); err != nil {
		return fmt.Errorf("no pude abrir %s con %s: %w", e.File, editor.Name(c.Editor), err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Abierto %s con %s\n", e.ID, editor.Name(c.Editor))
	return nil
}

func newListCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Lista las entradas de la carpeta activa y abre la que elijas",
		Long: `Lista las entradas vigentes del paquete, con paginado. En una terminal puedes
moverte con las flechas y abrir la elegida con Enter en tu editor (ver bita
editor). Si la salida no es una terminal, imprime la lista sin interacción.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			list, err := loadListed(dir, all)
			if err != nil {
				return err
			}
			return chooseAndOpen(cmd, list)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "incluye también las entradas sustituidas")
	return cmd
}

func chooseAndOpen(cmd *cobra.Command, list []listedEntry) error {
	if len(list) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No hay entradas.")
		return nil
	}
	if !interactive() {
		for _, e := range list {
			fmt.Fprintln(cmd.OutOrStdout(), e.label())
		}
		return nil
	}
	labels := make([]string, len(list))
	for i, e := range list {
		labels[i] = e.label()
	}
	i, err := selectItem(os.Stdin, os.Stdout, "Entradas", labels, listPageSize)
	if errors.Is(err, errCancelled) {
		return nil
	}
	if err != nil {
		return err
	}
	return openEntry(cmd, list[i])
}

func newOpenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "open [id]",
		Short: "Abre una entrada en tu editor (sin id: elige de la lista)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			list, err := loadListed(dir, true)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				active := list[:0:0]
				for _, e := range list {
					if e.Status == bitpkg.StatusActive {
						active = append(active, e)
					}
				}
				return chooseAndOpen(cmd, active)
			}
			e, err := findListed(list, args[0])
			if err != nil {
				return err
			}
			return openEntry(cmd, e)
		},
	}
}

func newEditorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "editor",
		Short: "Muestra el editor con el que bita open abre las entradas",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := userconfig.Load()
			if err != nil {
				return err
			}
			if len(c.Editor) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "Sin editor elegido (se pregunta al abrir la primera vez; cámbialo con bita editor set).")
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), editor.Name(c.Editor))
			return nil
		},
	}
	set := &cobra.Command{
		Use:     "set [code|obsidian|system|comando...]",
		Short:   "Elige el editor predeterminado (sin argumentos: lista los detectados)",
		Example: "  bita editor set\n  bita editor set code\n  bita editor set obsidian\n  bita editor set notepad++",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := userconfig.Load()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				err = pickEditor(c)
			} else {
				c.Editor = args
				err = c.Save()
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Editor: %s\n", editor.Name(c.Editor))
			return nil
		},
	}
	set.Flags().SetInterspersed(false)
	cmd.AddCommand(set)
	return cmd
}
