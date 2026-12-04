package cli

import (
	"fmt"
	"os"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/mothylag/bitacora-cli/internal/hook"
	"github.com/mothylag/bitacora-cli/internal/query"
)

func newHookCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "Integración con hooks de agentes (Claude Code)",
	}
	cmd.AddCommand(newHookSessionStartCmd(), newHookInstallCmd())
	return cmd
}

func newHookSessionStartCmd() *cobra.Command {
	var versionRange string
	var maxChars int
	cmd := &cobra.Command{
		Use:   "session-start",
		Short: "Hook SessionStart: inyecta el índice del contexto al abrir la sesión",
		Long: `Pensado para que lo ejecute Claude Code (hook SessionStart), no a mano. Lee el
payload JSON de stdin y escribe en stdout el índice del contexto (ids, títulos
y tags, más las reglas que siempre aplican) para que el agente lo tenga desde
el primer mensaje y lea solo las entradas que encajan con su tarea.

Busca el paquete en el directorio de la sesión o en sus padres. Nunca rompe el
arranque del agente: si no hay paquete o algo falla, no imprime nada y sale con
código 0 (el motivo va a stderr).

Con BITA_TOKEN ves solo las capas del token; sin él, todas (modo local).`,
		Example: "  bita hook session-start --max-chars 4000",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := runHookSessionStart(cmd, versionRange, maxChars); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "bita hook:", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&versionRange, "version", "", "rango de versión a fijar (por defecto latest)")
	cmd.Flags().IntVar(&maxChars, "max-chars", hook.DefaultMaxChars, "tope de caracteres del texto inyectado")
	return cmd
}

func runHookSessionStart(cmd *cobra.Command, versionRange string, maxChars int) error {
	in := hook.ReadInput(cmd.InOrStdin())
	dir := in.Cwd
	if dir == "" {
		var err error
		if dir, err = cwd(); err != nil {
			return err
		}
	}
	root, ok := hook.FindRoot(dir)
	if !ok {
		return nil // no package here: nothing to inject
	}
	_, st, err := openPackage(root)
	if err != nil {
		return err
	}
	defer st.Close()
	svc, err := query.NewService(root, st)
	if err != nil {
		return err
	}
	p := query.LocalPrincipal()
	if token := os.Getenv(tokenEnv); token != "" {
		tok, err := st.Authenticate(token)
		if err != nil {
			return fmt.Errorf("%s: %w", tokenEnv, err)
		}
		p = query.Principal{Consumer: tok.ID, Layers: tok.Layers}
	}
	return hook.Run(cmd.Context(), svc.For(p), versionRange, maxChars, cmd.OutOrStdout())
}

func newHookInstallCmd() *cobra.Command {
	var maxChars int
	var command string
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Registra el hook SessionStart en .claude/settings.json del proyecto",
		Long: `Añade el hook SessionStart a .claude/settings.json en la raíz del paquete,
conservando el resto del archivo. Si ya está, no hace nada.

Por defecto el comando es "` + hook.Command + `" y necesita bita en el PATH. Si no
lo está (p. ej. en Windows), usa --command con la ruta completa:
  bita hook install --command "C:/tools/bita.exe hook session-start"`,
		Example: "  bita hook install\n  bita hook install --max-chars 4000",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			root, ok := hook.FindRoot(dir)
			if !ok {
				return fmt.Errorf("no hay un paquete de Bitácora en %s; ejecuta bita init", dir)
			}
			c := command
			if c == "" {
				c = hook.Command
			}
			if maxChars > 0 {
				c += " --max-chars " + strconv.Itoa(maxChars)
			}
			changed, path, err := hook.Install(root, c)
			if err != nil {
				return err
			}
			if !changed {
				fmt.Fprintf(cmd.OutOrStdout(), "El hook ya estaba en %s\n", path)
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "✔ Hook SessionStart registrado en %s\nAbre una sesión nueva de Claude Code en este proyecto para usarlo.\n", path)
			return nil
		},
	}
	cmd.Flags().IntVar(&maxChars, "max-chars", 0, "tope de caracteres (por defecto el del comando)")
	cmd.Flags().StringVar(&command, "command", "", "comando completo del hook (por defecto \""+hook.Command+"\")")
	return cmd
}
