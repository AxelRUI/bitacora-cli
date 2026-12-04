package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/mothylag/bitacora-cli/internal/userconfig"
)

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Configuración personal de bita (no se comparte con el equipo)",
		Long: `Preferencias de quien usa bita: viven fuera del paquete, así que no viajan
con .bitacora/settings.json. Un valor aquí gana al de settings.json.

Claves:
` + configKeysHelp(),
	}

	set := &cobra.Command{
		Use:   "set <clave> <valor>...",
		Short: "Define una clave (tags.command recibe el comando completo)",
		Example: "  bita config set tags.model haiku\n" +
			"  bita config set tags.command pwsh -NoProfile -File C:/tools/tags.ps1",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return editConfig(cmd, func(c *userconfig.Config) error { return c.Set(args[0], args[1:]) })
		},
	}
	// Lo que sigue a la clave es el comando: sus flags (-File) no son de bita.
	set.Flags().SetInterspersed(false)

	cmd.AddCommand(
		set,
		&cobra.Command{
			Use:   "list",
			Short: "Muestra los valores definidos y el archivo que los guarda",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				c, err := userconfig.Load()
				if err != nil {
					return err
				}
				p, _ := userconfig.Path()
				fmt.Fprintf(cmd.OutOrStdout(), "Archivo: %s\n", p)
				for _, k := range userconfig.Keys {
					v, _ := c.Get(k.Name)
					if v == "" {
						v = "(sin definir)"
					}
					fmt.Fprintf(cmd.OutOrStdout(), "%-14s %s\n", k.Name, v)
				}
				return nil
			},
		},
		&cobra.Command{
			Use:   "get <clave>",
			Short: "Muestra el valor de una clave",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := userconfig.Load()
				if err != nil {
					return err
				}
				v, err := c.Get(args[0])
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), v)
				return nil
			},
		},
		&cobra.Command{
			Use:   "unset <clave>",
			Short: "Quita una clave",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return editConfig(cmd, func(c *userconfig.Config) error { return c.Unset(args[0]) })
			},
		},
	)
	return cmd
}

func configKeysHelp() string {
	s := ""
	for _, k := range userconfig.Keys {
		s += fmt.Sprintf("  %-14s %s\n", k.Name, k.Help)
	}
	return s
}

func editConfig(cmd *cobra.Command, edit func(*userconfig.Config) error) error {
	c, err := userconfig.Load()
	if err != nil {
		return err
	}
	if err := edit(c); err != nil {
		return err
	}
	if err := c.Save(); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Guardado.")
	return nil
}
