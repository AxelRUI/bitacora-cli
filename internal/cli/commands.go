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
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/mothylag/bitacora/internal/api"
	"github.com/mothylag/bitacora/internal/bitpkg"
	"github.com/mothylag/bitacora/internal/mcpserver"
	"github.com/mothylag/bitacora/internal/proposal"
	"github.com/mothylag/bitacora/internal/query"
	"github.com/mothylag/bitacora/internal/store"
	"github.com/mothylag/bitacora/internal/version"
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
  .bitacora/AGENTS.md      guía para agentes (LLMs): cómo leer y llenar las
                           secciones con el formato de entrada correcto

Si el repositorio ya tiene código y las secciones están vacías, init lo
detecta y sugiere pedirle a tu agente el levantamiento inicial descrito en
.bitacora/AGENTS.md.

El paquete se versiona en su propio repositorio git (.bitacora/.git),
independiente del repositorio de código del proyecto. bita nunca modifica el
repositorio del proyecto; si existe y no ignora .bitacora/, init te indica
cómo ignorarlo.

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
	guide := bitpkg.Dir + "/" + bitpkg.GuideFile

	var b strings.Builder
	switch {
	case !res.AlreadyInitialized():
		fmt.Fprintf(&b, "✔ Paquete %q inicializado en %s/\n", res.Config.Name, bitpkg.Dir)
		fmt.Fprintf(&b, "  secciones (%s): %s\n", ctxDir, strings.Join(res.Config.Sections, ", "))
		fmt.Fprintf(&b, "  guía para agentes: %s\n", guide)
		fmt.Fprintf(&b, "  repositorio del paquete (%s/.git), independiente del de tu proyecto", bitpkg.Dir)
	case res.Changed():
		fmt.Fprintf(&b, "✔ Paquete %q ya inicializado; se completó lo faltante", res.Config.Name)
		if len(res.CreatedSections) > 0 {
			fmt.Fprintf(&b, "\n  secciones creadas (%s): %s", ctxDir, strings.Join(res.CreatedSections, ", "))
		}
		if res.CreatedSettings {
			fmt.Fprintf(&b, "\n  creado %s/%s", bitpkg.Dir, bitpkg.SettingsFile)
		}
		if res.CreatedGuide {
			fmt.Fprintf(&b, "\n  creado %s", guide)
		}
		if res.CreatedRepo {
			fmt.Fprintf(&b, "\n  creado el repositorio del paquete (%s/.git)", bitpkg.Dir)
		}
		if res.UpdatedIgnore {
			fmt.Fprintf(&b, "\n  %s/%s ignora el estado local (%s/)", bitpkg.Dir, bitpkg.PackageIgnoreFile, bitpkg.StateDir)
		}
	default:
		fmt.Fprintf(&b, "✔ Paquete %q ya inicializado; nada que hacer", res.Config.Name)
	}
	writeProjectRepoAdvice(&b, res.Project)
	if res.NeedsBootstrap() {
		noun := "archivos"
		if res.ProjectFiles == 1 {
			noun = "archivo"
		}
		fmt.Fprintf(&b, "\n\nEl repositorio ya tiene código (%d %s) y el contexto está vacío.\n", res.ProjectFiles, noun)
		b.WriteString("Siguiente paso: pídele a tu agente de desarrollo:\n\n")
		fmt.Fprintf(&b, "  \"Lee %s y haz el levantamiento inicial del contexto de este proyecto.\"", guide)
	}
	return b.String(), nil
}

// writeProjectRepoAdvice tells the user how to keep the project's code repo
// from versioning .bitacora/, which has its own repository. bita never changes
// the project repo itself.
func writeProjectRepoAdvice(b *strings.Builder, p bitpkg.ProjectRepo) {
	ignore := fmt.Sprintf("  echo '/%s/' >> .gitignore      (compartido con el equipo)\n"+
		"  echo '/%s/' >> .git/info/exclude   (solo en tu copia)", bitpkg.Dir, bitpkg.Dir)
	switch {
	case p.TracksPackage:
		fmt.Fprintf(b, "\n\n⚠ El repositorio de código del proyecto todavía versiona %s/.\n", bitpkg.Dir)
		fmt.Fprintf(b, "Bitácora ahora lo versiona en su propio repositorio (%s/.git). Para sacarlo\n", bitpkg.Dir)
		b.WriteString("del repositorio del proyecto (no borra los archivos):\n\n")
		fmt.Fprintf(b, "  git rm -r --cached %s", bitpkg.Dir)
		if !p.IgnoresPackage {
			b.WriteString("\n\ny luego ignóralo con una de estas opciones:\n\n" + ignore)
		}
	case p.NeedsIgnore():
		fmt.Fprintf(b, "\n\nNota: %s/ tiene su propio repositorio git. Para que el repositorio del\n", bitpkg.Dir)
		b.WriteString("proyecto no lo agregue como repositorio embebido, ignóralo con una de estas opciones:\n\n" + ignore)
	}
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
		Long: `Marca la entrada <id> como 'superseded' (reemplazada) y registra en la entrada indicada
por --by que la reemplaza. La entrada reemplazada no se borra: queda como
historia junto con su motivo. Este cambio implica un incremento mayor de versión.`,
		Example: "  bita supersede tech-01J9X2 --by arch-01JD8K",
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
		Long: `Convierte tus cambios locales (entradas nuevas, editadas o reemplazadas) en
una propuesta para revisión y muestra los revisores asignados según los
responsables (owners) de cada sección afectada.

Antes de proponer valida las entradas que cambiaste: frontmatter, ID único,
sección y capa declaradas, y supersedes apuntando a entradas existentes.

Al crearla, el paquete queda en la propuesta: si sigues editando, vuelve a
ejecutar bita propose para agregar los cambios. Los consumidores (API y MCP)
no ven la propuesta hasta que se aprueba con bita approve.

Por ahora las propuestas son locales (no hay servidor todavía).`,
		Example: `  bita propose -m "Comunicación interna vía gRPC"`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runPropose(dir, message)
			return printResult(cmd, out, err)
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "descripción de la propuesta")
	_ = cmd.MarkFlagRequired("message")
	return cmd
}

// openWorkspace opens the package at dir for the contribution flow. The
// caller must close the returned store.
func openWorkspace(dir string) (*proposal.Workspace, *store.Store, error) {
	_, st, err := openPackage(dir)
	if err != nil {
		return nil, nil, err
	}
	w, err := proposal.Open(dir, st)
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return w, st, nil
}

func runPropose(dir, message string) (string, error) {
	w, st, err := openWorkspace(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	res, err := w.Propose(message)
	if err != nil {
		return "", err
	}
	p := res.Proposal
	var b strings.Builder
	if res.Updated {
		fmt.Fprintf(&b, "Propuesta %s actualizada: %s\n", p.ID(), p.Message)
	} else {
		fmt.Fprintf(&b, "Propuesta %s creada: %s\n", p.ID(), message)
	}
	fmt.Fprintf(&b, "Base: %s · incremento estimado: %s\n", p.BaseVersion, res.Bump)
	writeChanges(&b, res.Changes)

	b.WriteString("\nRevisores:\n")
	for _, s := range p.Sections {
		who := res.Reviewers[s]
		if len(who) == 0 {
			fmt.Fprintf(&b, "  %s: sin responsables (cualquiera puede aprobar)\n", proposal.SectionName(s))
		} else {
			fmt.Fprintf(&b, "  %s: %s\n", proposal.SectionName(s), strings.Join(who, ", "))
		}
	}
	if len(res.Warnings) > 0 {
		b.WriteString("\nAvisos (entradas que la propuesta no toca):\n")
		for _, pr := range res.Warnings {
			fmt.Fprintf(&b, "  %s\n", pr.Error())
		}
	}
	fmt.Fprintf(&b, "\nEl paquete quedó en la propuesta %s: si sigues editando, agrega los cambios con\n", p.ID())
	b.WriteString("bita propose -m \"...\". La API y el MCP no la ven hasta que se apruebe:\n")
	fmt.Fprintf(&b, "  bita approve %s", p.ID())
	return b.String(), nil
}

var changeMarks = map[proposal.Kind]string{
	proposal.KindNew:        "+",
	proposal.KindModified:   "~",
	proposal.KindSuperseded: "⇢",
	proposal.KindObsoleted:  "×",
	proposal.KindDeleted:    "-",
	proposal.KindPackage:    "*",
}

// writeChanges lists changes entry by entry.
func writeChanges(b *strings.Builder, changes []proposal.Change) {
	fmt.Fprintf(b, "\nCambios (%d):\n", len(changes))
	tw := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
	for _, c := range changes {
		where := c.Section
		if c.Kind == proposal.KindPackage {
			where = "paquete"
		}
		fmt.Fprintf(tw, "  %s %s\t%s\t%s\t%s\n", changeMarks[c.Kind], c.Label(), where, c.Kind, c.Title)
	}
	tw.Flush()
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
		Short: "Aprueba una propuesta y publica la versión (responsables de sección)",
		Long: `Aprueba la propuesta indicada, la integra en la versión actual con un merge
de tres vías y publica una versión nueva. Sin argumento, usa la propuesta en
curso o, si solo hay una abierta, esa.

Solo puede aprobar quien sea responsable (owners en config.yml, según tu
user.email de git) de todas las secciones que la propuesta toca; "*" son los
administradores del paquete. Las secciones sin responsables las aprueba
cualquiera.

Incremento de versión: mayor si una entrada reemplaza a otra, o se obsoleta o
elimina una regla activa; menor por entradas nuevas; parche por ediciones.
La primera versión publicada es 1.0.0.

Si otra propuesta aprobada modificó las mismas entradas, hay un conflicto
estructural y no se aprueba. La aprobación queda registrada en la auditoría.`,
		Example: "  bita approve\n  bita approve prop-42",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runApprove(dir, optionalArg(args))
			return printResult(cmd, out, err)
		},
	}
}

func runApprove(dir, id string) (string, error) {
	w, st, err := openWorkspace(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	p, err := w.Pick(id)
	if err != nil {
		return "", err
	}
	res, err := w.Approve(p)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	prev := res.Previous
	if prev == "" {
		prev = "ninguna"
	}
	fmt.Fprintf(&b, "Propuesta %s aprobada por %s: %s\n", p.ID(), p.ApprovedBy, p.Message)
	fmt.Fprintf(&b, "Versión publicada: %s (incremento %s; anterior: %s)\n", res.Version, res.Bump, prev)
	writeChanges(&b, res.Changes)
	if res.SelfApproved {
		b.WriteString("\nAviso: auto-aprobación (eres el autor de la propuesta).\n")
	}
	if len(res.Unguarded) > 0 {
		names := make([]string, len(res.Unguarded))
		for i, s := range res.Unguarded {
			names[i] = proposal.SectionName(s)
		}
		fmt.Fprintf(&b, "\nAviso: sin responsables en %s; defínelos en owners de %s.\n", strings.Join(names, ", "), bitpkg.ConfigFile)
	}
	for _, wmsg := range res.Warnings {
		fmt.Fprintf(&b, "\nAviso: %s\n", wmsg)
	}
	fmt.Fprintf(&b, "\nLas sesiones nuevas de la API y el MCP ya usan la versión %s; las abiertas siguen en su versión fijada.", res.Version)
	return b.String(), nil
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

// --- consumption: shared helpers --------------------------------------------

// tokenEnv is the environment variable that carries a consumer token. Tokens
// are never accepted as flags, so they do not end up in shell history or in
// process listings.
const tokenEnv = "BITA_TOKEN"

// openPackage loads the package at root and opens its metadata store.
func openPackage(root string) (*bitpkg.Config, *store.Store, error) {
	cfg, err := bitpkg.LoadConfig(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("no hay un paquete de Bitácora en %s; ejecuta bita init", root)
	}
	if err != nil {
		return nil, nil, err
	}
	st, err := store.Open(filepath.Join(bitpkg.StatePath(root), store.FileName))
	if err != nil {
		return nil, nil, err
	}
	return cfg, st, nil
}

func cwd() (string, error) { return os.Getwd() }

// --- serve ------------------------------------------------------------------

// DefaultAddr is where `bita serve` listens by default: loopback only. To
// expose it, put it behind a TLS-terminating proxy and pass --addr.
const DefaultAddr = "127.0.0.1:7420"

func newServeCmd() *cobra.Command {
	var addr string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Sirve la API de consulta de contexto por HTTP",
		Long: `Inicia la API de consulta del paquete del directorio actual. Los agentes y
clientes sin MCP (CI, bots) abren una sesión, que fija una versión, y consultan
el índice, secciones, entradas y búsquedas de esa versión.

Cada petición requiere el header "Authorization: Bearer <token>" (crea tokens
con bita token create). El token define qué capas puede leer el consumidor.
Cada consulta queda en la auditoría (bita session show <id>).

Por defecto escucha solo en ` + DefaultAddr + `. Para exponerla en red, ponla
detrás de un proxy con TLS: los tokens nunca deben viajar sin cifrar.

Rutas:
  POST /v1/sessions                          {"version": "^1.2"}
  GET  /v1/sessions/{sid}/index
  GET  /v1/sessions/{sid}/sections/{section}
  GET  /v1/sessions/{sid}/entries/{id}
  GET  /v1/sessions/{sid}/search?q=...&section=...&limit=N`,
		Example: "  bita serve\n  bita serve --addr 0.0.0.0:7420",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runServe(ctx, dir, addr, cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVar(&addr, "addr", DefaultAddr, "dirección donde escuchar (host:puerto)")
	return cmd
}

// runServe serves the API until ctx is done. Logs go to logOut.
func runServe(ctx context.Context, dir, addr string, logOut io.Writer) error {
	cfg, st, err := openPackage(dir)
	if err != nil {
		return err
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(logOut, nil))
	svc, err := query.NewService(dir, st)
	if err != nil {
		return err
	}
	svc.OnWarnings = func(commit string, warnings []string) {
		for _, w := range warnings {
			log.Warn("entrada ignorada", "commit", commit, "detalle", w)
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           api.NewHandler(svc, st, log),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	log.Info("API de Bitácora escuchando", "paquete", cfg.Name, "addr", "http://"+ln.Addr().String())
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		log.Info("deteniendo la API")
		return srv.Shutdown(shutdown)
	}
}

// --- mcp --------------------------------------------------------------------

func newMCPCmd() *cobra.Command {
	var versionRange, apiURL string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Servidor MCP (stdio) para que tu agente consulte el contexto",
		Long: `Inicia un servidor MCP por stdio. Ofrece las herramientas bitacora_index,
bitacora_read y bitacora_search, y el índice como recurso bitacora://index.

Cada conexión abre una sesión que fija una versión del paquete al primer uso;
todas sus consultas usan esa versión aunque se publique otra mientras tanto.

Modos:
  local   (por defecto) lee el paquete del directorio actual. Sin token tienes
          acceso a todas las capas; con BITA_TOKEN ves solo las capas del token.
  remoto  con --api, consulta una API de Bitácora (bita serve) usando el token
          de la variable BITA_TOKEN.

Versión: latest (por defecto), 1.2.3, ^1.2, ~1.2, 1.x, o main para el último
commit sin publicar. Sin versiones publicadas, latest usa el último commit.

Ejemplo de configuración para un cliente MCP:
  {"mcpServers": {"bitacora": {"command": "bita", "args": ["mcp"]}}}`,
		Example: "  bita mcp\n  bita mcp --version ^1.2\n  BITA_TOKEN=bita_... bita mcp --api https://bitacora.empresa.com",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runMCP(ctx, dir, versionRange, apiURL, os.Getenv(tokenEnv), &mcp.StdioTransport{})
		},
	}
	cmd.Flags().StringVar(&versionRange, "version", "", "rango de versión a fijar (por defecto latest)")
	cmd.Flags().StringVar(&apiURL, "api", "", "URL de una API de Bitácora remota (usa BITA_TOKEN)")
	return cmd
}

// runMCP serves MCP over transport until the client disconnects or ctx ends.
// stdout belongs to the protocol: nothing else may be printed there.
func runMCP(ctx context.Context, dir, versionRange, apiURL, token string, transport mcp.Transport) error {
	if _, err := version.ParseRange(versionRange); err != nil && versionRange != query.MainBranch {
		return err
	}
	var backend query.Backend
	if apiURL != "" {
		c, err := api.NewClient(apiURL, token)
		if err != nil {
			return err
		}
		backend = c
	} else {
		_, st, err := openPackage(dir)
		if err != nil {
			return err
		}
		defer st.Close()
		svc, err := query.NewService(dir, st)
		if err != nil {
			return err
		}
		p := query.LocalPrincipal()
		if token != "" {
			tok, err := st.Authenticate(token)
			if err != nil {
				return fmt.Errorf("%s: %w", tokenEnv, err)
			}
			p = query.Principal{Consumer: tok.ID, Layers: tok.Layers}
		}
		backend = svc.For(p)
	}
	srv := mcpserver.New(backend, mcpserver.Options{VersionRange: versionRange, Version: Version})
	return srv.Run(ctx, transport)
}

// --- token ------------------------------------------------------------------

func newTokenCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Gestiona los tokens de consumidores de la API y MCP",
		Long: `Los tokens identifican a quien consume el contexto (agentes, CI, bots) y
definen qué capas puede leer. Se guarda solo su hash: el valor se muestra una
vez al crearlo. Pásalo en el header Authorization: Bearer o en la variable
BITA_TOKEN, nunca en una URL.`,
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(newTokenCreateCmd(), newTokenListCmd(), newTokenLayersCmd(), newTokenRevokeCmd())
	return cmd
}

func newTokenCreateCmd() *cobra.Command {
	var name, role, layers, expires string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Crea un token y lo muestra una sola vez",
		Long: `Crea un token para un consumidor. --layers lista las capas que podrá leer
(declaradas en .bitacora/config.yml). --expires acepta 30d, 12h, 90m o
"never". Roles: ` + strings.Join(store.Roles, ", ") + `.`,
		Example: "  bita token create --name ci --layers publica --expires 90d\n" +
			"  bita token create --name agente-ana --layers publica,socios,interna",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runTokenCreate(dir, name, role, layers, expires)
			return printResult(cmd, out, err)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "nombre descriptivo del consumidor (obligatorio)")
	cmd.Flags().StringVar(&role, "role", store.RoleConsumer, "rol del token")
	cmd.Flags().StringVar(&layers, "layers", "", "capas que puede leer, separadas por coma (obligatorio)")
	cmd.Flags().StringVar(&expires, "expires", "90d", "vigencia: 30d, 12h, 90m o never")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("layers")
	return cmd
}

func runTokenCreate(dir, name, role, layersCSV, expires string) (string, error) {
	cfg, st, err := openPackage(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	if strings.TrimSpace(name) == "" {
		return "", errors.New("--name no puede estar vacío")
	}
	var layers []string
	for _, l := range strings.Split(layersCSV, ",") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		if !slices.Contains(cfg.Layers, l) {
			return "", fmt.Errorf("capa %q no declarada en %s (capas: %s)", l, bitpkg.ConfigFile, strings.Join(cfg.Layers, ", "))
		}
		if !slices.Contains(layers, l) {
			layers = append(layers, l)
		}
	}
	ttl, err := parseTTL(expires)
	if err != nil {
		return "", err
	}
	secret, tok, err := st.CreateToken(name, role, layers, ttl)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "✔ Token %s creado para %q (rol %s, capas: %s, %s)\n\n", tok.ID, tok.Name, tok.Role, strings.Join(tok.Layers, ", "), describeExpiry(tok))
	fmt.Fprintf(&b, "  %s\n\n", secret)
	b.WriteString("Guárdalo ahora: no se vuelve a mostrar. Úsalo en el header\n")
	fmt.Fprintf(&b, "Authorization: Bearer o en la variable %s. Revócalo con: bita token revoke %s", tokenEnv, tok.ID)
	return b.String(), nil
}

// parseTTL parses 30d, 12h, 90m or "never" (0 = no expiry).
func parseTTL(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "never" || s == "nunca" {
		return 0, nil
	}
	bad := fmt.Errorf("--expires %q inválido: usa 30d, 12h, 90m o never", s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n <= 0 {
			return 0, bad
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, bad
	}
	return d, nil
}

func describeExpiry(t *store.Token) string {
	if t.ExpiresAt == nil {
		return "no expira"
	}
	return "expira " + t.ExpiresAt.Local().Format("2006-01-02 15:04")
}

func newTokenLayersCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "layers",
		Short: "Lista las capas disponibles para los tokens",
		Long: `Lista las capas de visibilidad declaradas en config.yml, en orden, y cuántos
tokens activos pueden leer cada una. Un token solo ve las entradas cuya capa
(campo layer) está entre las suyas.`,
		Example: "  bita token layers",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runTokenLayers(dir, time.Now())
			return printResult(cmd, out, err)
		},
	}
}

func runTokenLayers(dir string, now time.Time) (string, error) {
	cfg, st, err := openPackage(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	toks, err := st.ListTokens()
	if err != nil {
		return "", err
	}
	active := map[string]int{}
	for _, t := range toks {
		if t.Active(now) {
			for _, l := range t.Layers {
				active[l]++
			}
		}
	}
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CAPA\tTOKENS ACTIVOS")
	for _, l := range cfg.Layers {
		fmt.Fprintf(tw, "%s\t%d\n", l, active[l])
	}
	tw.Flush()
	fmt.Fprintf(&b, "\nCapas declaradas en %s/%s. Ejemplo:\n  bita token create --name <nombre> --layers %s",
		bitpkg.Dir, bitpkg.ConfigFile, strings.Join(cfg.Layers, ","))
	return b.String(), nil
}

func newTokenListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Lista los tokens (sin sus valores)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runTokenList(dir, time.Now())
			return printResult(cmd, out, err)
		},
	}
}

func runTokenList(dir string, now time.Time) (string, error) {
	_, st, err := openPackage(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	toks, err := st.ListTokens()
	if err != nil {
		return "", err
	}
	if len(toks) == 0 {
		return "No hay tokens. Crea uno con: bita token create --name <nombre> --layers <capas>", nil
	}
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNOMBRE\tROL\tCAPAS\tESTADO")
	for _, t := range toks {
		state := "activo, " + describeExpiry(&t)
		switch {
		case t.RevokedAt != nil:
			state = "revocado " + t.RevokedAt.Local().Format("2006-01-02")
		case !t.Active(now):
			state = "expirado"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", t.ID, t.Name, t.Role, strings.Join(t.Layers, ","), state)
	}
	tw.Flush()
	return strings.TrimRight(b.String(), "\n"), nil
}

func newTokenRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "revoke <id>",
		Short:   "Revoca un token; deja de funcionar de inmediato",
		Example: "  bita token revoke k3j9q2a1",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runTokenRevoke(dir, args[0])
			return printResult(cmd, out, err)
		},
	}
}

func runTokenRevoke(dir, id string) (string, error) {
	_, st, err := openPackage(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	if err := st.RevokeToken(id); err != nil {
		return "", err
	}
	return fmt.Sprintf("✔ Token %s revocado", id), nil
}

// --- session ----------------------------------------------------------------

func newSessionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "session",
		Short: "Consulta sesiones de consumo y su auditoría",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "show <id>",
		Short: "Muestra la versión fijada y todo lo que consultó una sesión",
		Long: `Reconstruye qué contexto tenía un agente: la versión y el commit que fijó
su sesión, qué capas podía leer y cada consulta que hizo, con las entradas que
recibió. El id de sesión aparece en el índice (línea Bita-Session).`,
		Example: "  bita session show ses_abcd1234efgh5678",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runSessionShow(dir, args[0])
			return printResult(cmd, out, err)
		},
	})
	return cmd
}

func runSessionShow(dir, id string) (string, error) {
	_, st, err := openPackage(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	sess, err := st.GetSession(id)
	if err != nil {
		return "", err
	}
	evs, err := st.SessionAudit(id)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Sesión %s\n", sess.ID)
	fmt.Fprintf(&b, "  paquete:    %s\n", sess.Package)
	fmt.Fprintf(&b, "  versión:    %s (pedida: %s)\n", sess.Version, sess.Range)
	fmt.Fprintf(&b, "  commit:     %s\n", sess.Commit)
	fmt.Fprintf(&b, "  consumidor: %s\n", sess.Consumer)
	fmt.Fprintf(&b, "  capas:      %s\n", strings.Join(sess.Layers, ", "))
	fmt.Fprintf(&b, "  inicio:     %s\n", sess.CreatedAt.Local().Format("2006-01-02 15:04:05"))

	consulted := map[string]bool{}
	fmt.Fprintf(&b, "\nConsultas (%d):\n", len(evs))
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, ev := range evs {
		target := ev.Target
		if target == "" {
			target = "-"
		}
		result := fmt.Sprintf("%d entradas", len(ev.Results))
		if ev.Op == "entry" {
			result = "no encontrada"
			if len(ev.Results) > 0 {
				result = "leída"
			}
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", ev.At.Local().Format("15:04:05"), ev.Op, target, result)
		if ev.Op == "entry" || ev.Op == "section" {
			for _, r := range ev.Results {
				consulted[r] = true
			}
		}
	}
	tw.Flush()
	read := make([]string, 0, len(consulted))
	for id := range consulted {
		read = append(read, id)
	}
	slices.Sort(read)
	fmt.Fprintf(&b, "\nEntradas leídas completas (%d): %s", len(read), strings.Join(read, ", "))
	return strings.TrimRight(b.String(), "\n"), nil
}
