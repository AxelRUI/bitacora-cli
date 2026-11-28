package cli

// Command catalog for `bita`.
//
// Each command has two parts:
//   - newXxxCmd: Cobra definition with its docs (Use, Short, Long, Example),
//     argument validation and flags.
//   - runXxx: handler with the logic. Takes already-parsed arguments and returns
//     the text to print. Commands not implemented yet return a placeholder.
//
// To add a command: write both functions here and register it in root.go.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mothylag/bitacora/internal/bitpkg"
)

// notImplemented builds the placeholder message shared by unimplemented handlers.
func notImplemented(cmd string, detail string) string {
	if detail == "" {
		return fmt.Sprintf("bita %s: no implementado todavía", cmd)
	}
	return fmt.Sprintf("bita %s: no implementado todavía (%s)", cmd, detail)
}

// printResult adapts a (string, error) handler to Cobra's RunE.
func printResult(cmd *cobra.Command, out string, err error) error {
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), out)
	return err
}

// --- init -------------------------------------------------------------------

func newInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init [nombre]",
		Short: "Prepara un paquete de contexto en el directorio actual",
		Long: `Inicializa un paquete de Bitácora en el directorio actual. Todo vive dentro
de .bitacora/ para no llenar la raíz del proyecto:

  .bitacora/config.yml     definición del paquete (nombre, secciones, capas)
  .bitacora/settings.json  ajustes de la herramienta (contextDir: dónde viven
                           las secciones, relativo a .bitacora/)
  .bitacora/context/       una carpeta por sección mínima (logica-negocio,
                           decisiones-tecnicas, arquitectura, convenciones)

Si el directorio no es un repositorio, lo crea; si ya lo es (p. ej. el de tu
proyecto), lo reutiliza y solo registra .bitacora/ sin tocar tus otros cambios.

Si se omite el nombre, se usa el del directorio actual. Es seguro ejecutarlo
de nuevo: solo completa lo que falte.`,
		Example: "  bita init\n  bita init pagos",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := os.Getwd()
			if err != nil {
				return err
			}
			out, err := runInit(dir, optionalArg(args))
			return printResult(cmd, out, err)
		},
	}
}

func runInit(dir, name string) (string, error) {
	res, err := bitpkg.Init(dir, name)
	if err != nil {
		return "", err
	}
	ctxDir := filepath.ToSlash(filepath.Join(bitpkg.Dir, filepath.Clean(res.Settings.ContextDir)))

	var b strings.Builder
	switch {
	case !res.AlreadyInitialized():
		fmt.Fprintf(&b, "✔ Paquete %q inicializado en %s/\n", res.Config.Name, bitpkg.Dir)
		fmt.Fprintf(&b, "  secciones (%s): %s", ctxDir, strings.Join(res.Config.Sections, ", "))
	case res.Changed():
		fmt.Fprintf(&b, "✔ Paquete %q ya inicializado; se completó lo faltante", res.Config.Name)
		if len(res.CreatedSections) > 0 {
			fmt.Fprintf(&b, "\n  secciones creadas (%s): %s", ctxDir, strings.Join(res.CreatedSections, ", "))
		}
		if res.CreatedSettings {
			fmt.Fprintf(&b, "\n  creado %s/%s", bitpkg.Dir, bitpkg.SettingsFile)
		}
		if res.CreatedRepo {
			b.WriteString("\n  creado el repositorio")
		}
	default:
		fmt.Fprintf(&b, "✔ Paquete %q ya inicializado; nada que hacer", res.Config.Name)
	}
	return b.String(), nil
}

// --- clone ------------------------------------------------------------------

func newCloneCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "clone <paquete>",
		Short: "Descarga un paquete de contexto existente",
		Long: `Clona localmente un paquete de contexto existente para poder consultarlo
y proponer cambios.`,
		Example: "  bita clone pagos",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runClone(args[0])
			return printResult(cmd, out, err)
		},
	}
}

func runClone(pkg string) (string, error) {
	return notImplemented("clone", "paquete="+pkg), nil
}

// --- sync -------------------------------------------------------------------

func newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "Trae la versión actual y actualiza la propuesta en curso",
		Long: `Descarga la versión publicada más reciente del paquete y rebasa sobre ella
la propuesta en curso. Si alguien modificó las mismas entradas, reporta
conflictos estructurales para resolverlos con 'bita resolve'.`,
		Example: "  bita sync",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runSync()
			return printResult(cmd, out, err)
		},
	}
}

func runSync() (string, error) {
	return notImplemented("sync", ""), nil
}

// --- new --------------------------------------------------------------------

func newNewCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "new <sección>",
		Short: "Crea una entrada nueva en una sección",
		Long: `Crea una entrada desde plantilla en la sección indicada, con un ID estable
generado automáticamente, y abre el editor para completarla.

La entrada es un archivo Markdown con frontmatter (id, section, status, layer,
supersedes, scope, tags, author).`,
		Example: "  bita new arquitectura\n  bita new decisiones-tecnicas",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runNew(args[0])
			return printResult(cmd, out, err)
		},
	}
}

func runNew(section string) (string, error) {
	return notImplemented("new", "sección="+section), nil
}

// --- supersede --------------------------------------------------------------

func newSupersedeCmd() *cobra.Command {
	var by string
	cmd := &cobra.Command{
		Use:   "supersede <id> --by <id>",
		Short: "Marca una entrada como reemplazada por otra",
		Long: `Marca la entrada <id> como 'reemplazada' y registra en la entrada indicada
por --by que la reemplaza. La entrada reemplazada no se borra: queda como
historia junto con su motivo. Este cambio implica un incremento mayor de versión.`,
		Example: "  bita supersede tec-01J9X2 --by arch-01JD8K",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runSupersede(args[0], by)
			return printResult(cmd, out, err)
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "ID de la entrada que reemplaza a <id>")
	_ = cmd.MarkFlagRequired("by")
	return cmd
}

func runSupersede(id, by string) (string, error) {
	return notImplemented("supersede", fmt.Sprintf("id=%s by=%s", id, by)), nil
}

// --- status -----------------------------------------------------------------

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "status",
		Short:   "Muestra entradas nuevas, modificadas y reemplazadas",
		Long:    `Lista los cambios locales respecto a la versión base, agrupados por entrada.`,
		Example: "  bita status",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runStatus()
			return printResult(cmd, out, err)
		},
	}
}

func runStatus() (string, error) {
	return notImplemented("status", ""), nil
}

// --- diff -------------------------------------------------------------------

func newDiffCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "diff",
		Short:   "Muestra diferencias agrupadas por entrada",
		Long:    `Muestra las diferencias contra la versión base agrupadas por entrada, no por línea.`,
		Example: "  bita diff",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runDiff()
			return printResult(cmd, out, err)
		},
	}
}

func runDiff() (string, error) {
	return notImplemented("diff", ""), nil
}

// --- check ------------------------------------------------------------------

func newCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Valida las entradas y busca conflictos semánticos",
		Long: `Ejecuta la validación local (frontmatter válido, ID único, supersedes
apuntando a entradas existentes, sección y capa válidas) y una revisión
semántica previa contra la versión actual: contradicciones, duplicados y
refinamientos, en todas las secciones.

Los hallazgos son sugerencias: nunca se aplica una resolución sin aprobación humana.`,
		Example: "  bita check",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runCheck()
			return printResult(cmd, out, err)
		},
	}
}

func runCheck() (string, error) {
	return notImplemented("check", ""), nil
}

// --- propose ----------------------------------------------------------------

func newProposeCmd() *cobra.Command {
	var message string
	cmd := &cobra.Command{
		Use:   "propose -m <mensaje>",
		Short: "Envía la propuesta de cambios para revisión",
		Long: `Envía los cambios locales como propuesta y la registra en el servidor.
Muestra los revisores asignados según los responsables de cada sección afectada.`,
		Example: `  bita propose -m "Comunicación interna vía gRPC"`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runPropose(message)
			return printResult(cmd, out, err)
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "descripción de la propuesta")
	_ = cmd.MarkFlagRequired("message")
	return cmd
}

func runPropose(message string) (string, error) {
	return notImplemented("propose", fmt.Sprintf("mensaje=%q", message)), nil
}

// --- resolve ----------------------------------------------------------------

func newResolveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resolve",
		Short: "Resuelve conflictos de forma interactiva, entrada por entrada",
		Long: `Recorre los conflictos estructurales (ediciones concurrentes) y semánticos
pendientes, uno por entrada, y permite elegir una versión, la otra o una
combinación. Cada resolución queda registrada.`,
		Example: "  bita resolve",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runResolve()
			return printResult(cmd, out, err)
		},
	}
}

func runResolve() (string, error) {
	return notImplemented("resolve", ""), nil
}

// --- review -----------------------------------------------------------------

func newReviewCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "review [propuesta]",
		Short: "Revisa propuestas pendientes (responsables de sección)",
		Long: `Sin argumentos, lista las propuestas pendientes en las secciones de las que
eres responsable. Con un ID de propuesta, muestra sus cambios y hallazgos
semánticos.`,
		Example: "  bita review\n  bita review prop-42",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runReview(optionalArg(args))
			return printResult(cmd, out, err)
		},
	}
}

func runReview(proposal string) (string, error) {
	return notImplemented("review", "propuesta="+proposal), nil
}

// --- approve ----------------------------------------------------------------

func newApproveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "approve [propuesta]",
		Short: "Aprueba una propuesta (responsables de sección)",
		Long: `Aprueba la propuesta indicada (o la que se está revisando) en las secciones
de las que eres responsable. La aprobación queda registrada en la auditoría.`,
		Example: "  bita approve prop-42",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runApprove(optionalArg(args))
			return printResult(cmd, out, err)
		},
	}
}

func runApprove(proposal string) (string, error) {
	return notImplemented("approve", "propuesta="+proposal), nil
}

// --- history ----------------------------------------------------------------

func newHistoryCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "history <id>",
		Short:   "Muestra la evolución de una entrada",
		Long:    `Muestra las versiones de una entrada y su cadena de reemplazos (supersedes).`,
		Example: "  bita history arch-01JD8K",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := runHistory(args[0])
			return printResult(cmd, out, err)
		},
	}
}

func runHistory(id string) (string, error) {
	return notImplemented("history", "id="+id), nil
}

// --- helpers ----------------------------------------------------------------

// optionalArg returns the first argument, or "" if there is none.
func optionalArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
