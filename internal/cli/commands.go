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
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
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

	"github.com/mothylag/bitacora-cli/internal/api"
	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/mcpserver"
	"github.com/mothylag/bitacora-cli/internal/proposal"
	"github.com/mothylag/bitacora-cli/internal/query"
	"github.com/mothylag/bitacora-cli/internal/review"
	"github.com/mothylag/bitacora-cli/internal/store"
	"github.com/mothylag/bitacora-cli/internal/version"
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
		Use:   "clone <origen> [directorio]",
		Short: "Descarga un paquete de contexto existente",
		Long: `Clona un paquete de contexto existente en .bitacora/ del directorio indicado
(por defecto, el actual) para consultarlo y proponer cambios. El origen es la
URL git del repositorio del paquete (SSH o HTTPS) o una ruta local.

El paquete queda en su propio repositorio (.bitacora/.git), en la versión
actual (rama main), con el origen registrado para que bita sync traiga las
versiones nuevas. bita nunca modifica el repositorio de código del proyecto;
si existe y no ignora .bitacora/, clone te indica cómo ignorarlo.

Las credenciales nunca van en la URL: usa SSH o un helper de credenciales de
git.`,
		Example: "  bita clone git@github.com:empresa/contexto-pagos.git\n" +
			"  bita clone https://git.empresa.com/contexto/pagos.git servicio-pagos\n" +
			"  bita clone ../contexto-pagos",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			if len(args) == 2 {
				dir = filepath.Join(dir, args[1])
			}
			out, err := runClone(dir, args[0])
			return printResult(cmd, out, err)
		},
	}
}

func runClone(dir, source string) (string, error) {
	res, err := bitpkg.Clone(dir, source)
	if err != nil {
		return "", err
	}
	ctxDir := filepath.ToSlash(filepath.Join(bitpkg.Dir, filepath.Clean(res.Settings.ContextDir)))
	latest := res.Latest
	if latest == "" {
		latest = "sin versiones publicadas todavía"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "✔ Paquete %q clonado en %s\n", res.Config.Name, bitpkg.PackagePath(dir))
	fmt.Fprintf(&b, "  origen:    %s\n", bitpkg.RedactSource(source))
	fmt.Fprintf(&b, "  versión:   %s\n", latest)
	fmt.Fprintf(&b, "  secciones (%s): %s\n", ctxDir, strings.Join(res.Config.Sections, ", "))
	fmt.Fprintf(&b, "  entradas:  %d", res.Entries)
	if res.CreatedSettings {
		fmt.Fprintf(&b, "\n  ⚠ faltaba %s/%s; se creó con valores por defecto", bitpkg.Dir, bitpkg.SettingsFile)
	}
	if len(res.Problems) > 0 {
		fmt.Fprintf(&b, "\n\n⚠ Entradas inválidas (%d):", len(res.Problems))
		for _, p := range res.Problems {
			fmt.Fprintf(&b, "\n  %s", p.Error())
		}
	}
	writeProjectRepoAdvice(&b, res.Project)
	b.WriteString("\n\nSiguientes pasos: crea una entrada con bita new <sección> y trae versiones\nnuevas con bita sync.")
	return b.String(), nil
}

// --- sync -------------------------------------------------------------------

// errSyncConflicts is returned after printing sync's output when the
// proposal could not be updated because of structural conflicts.
var errSyncConflicts = errors.New("la propuesta no se actualizó por conflictos estructurales")

func newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "Trae la versión actual y actualiza la propuesta en curso",
		Long: `Trae la versión más reciente del paquete desde su origen (si se clonó con
bita clone) y actualiza main hasta ella. Si estás en una propuesta, integra la
versión actual en ella con un merge de tres vías, de modo que quede basada en
la versión actual.

Tus cambios sin proponer se conservan, salvo que toquen las mismas entradas
que llegan: en ese caso sync no cambia nada y te pide proponerlos o
descartarlos. Si la propuesta y la versión actual modificaron las mismas
entradas, reporta los conflictos estructurales para resolverlos con
'bita resolve' y deja la propuesta como estaba.`,
		Example: "  bita sync",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runSync(dir)
			if out != "" {
				if _, perr := fmt.Fprintln(cmd.OutOrStdout(), out); perr != nil {
					return perr
				}
			}
			return err
		},
	}
}

func runSync(dir string) (string, error) {
	w, st, err := openWorkspace(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	res, err := w.Sync()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	switch {
	case res.Remote == "":
		fmt.Fprintf(&b, "Paquete local (sin origen remoto): la versión actual es %s.", res.Version)
	case res.MainUpdated:
		fmt.Fprintf(&b, "✔ Versión actual traída de %s: %s\n", res.Remote, res.Version)
		writeChanges(&b, res.MainChanges)
	case res.MainAhead:
		fmt.Fprintf(&b, "⚠ Tu main local tiene versiones que %s no tiene (versión local: %s).", res.Remote, res.Version)
	default:
		fmt.Fprintf(&b, "✔ Ya tienes la versión actual de %s: %s.", res.Remote, res.Version)
	}
	p := res.Proposal
	if p == nil {
		return strings.TrimRight(b.String(), "\n"), nil
	}
	b.WriteString("\n\n")
	switch {
	case len(res.Conflicts) > 0:
		fmt.Fprintf(&b, "⚠ La propuesta %s tiene conflictos estructurales con la versión %s:\n", p.ID(), res.Version)
		fmt.Fprintf(&b, "  estas entradas cambiaron en la propuesta y en la versión actual:\n  %s\n", strings.Join(res.Conflicts, "\n  "))
		b.WriteString("La propuesta quedó como estaba. Resuélvelos entrada por entrada con bita resolve.")
		return b.String(), errSyncConflicts
	case res.ProposalUpdated:
		fmt.Fprintf(&b, "✔ Propuesta %s actualizada sobre la versión %s", p.ID(), res.Version)
	default:
		fmt.Fprintf(&b, "✔ La propuesta %s ya está basada en la versión actual (%s)", p.ID(), res.Version)
	}
	writeChanges(&b, res.ProposalChanges)
	return strings.TrimRight(b.String(), "\n"), nil
}

// --- new --------------------------------------------------------------------

func newNewCmd() *cobra.Command {
	var layer, title string
	var noEdit bool
	cmd := &cobra.Command{
		Use:   "new <sección>",
		Short: "Crea una entrada nueva en una sección",
		Long: `Crea una entrada desde plantilla en la sección indicada, con un ID estable
generado automáticamente (prefijo de la sección + ULID), y abre el editor
($VISUAL o $EDITOR) para completarla. Al cerrar el editor valida la entrada.

La entrada es un archivo Markdown con frontmatter (id, section, status, layer,
supersedes, scope, tags, author). El autor es tu user.email de git; la capa,
si no indicas --layer, es la más restrictiva del paquete.

La entrada queda como cambio local: revísala con bita status y envíala con
bita propose.`,
		Example: "  bita new arquitectura\n" +
			"  bita new decisiones-tecnicas --title \"Los servicios internos usan gRPC\"\n" +
			"  bita new convenciones --layer publica --no-edit",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			res, err := runNew(dir, args[0], layer, title)
			if err != nil {
				return err
			}
			editor := editorCommand()
			if noEdit || editor == "" {
				out := res.summary()
				if !noEdit {
					out += "\n\nNo hay editor configurado ($VISUAL o $EDITOR); edítala directamente."
				}
				return printResult(cmd, out, nil)
			}
			if err := runEditor(editor, res.Path, cmd.OutOrStdout(), cmd.ErrOrStderr()); err != nil {
				return fmt.Errorf("%s\nel editor falló: %w", res.summary(), err)
			}
			return printResult(cmd, res.summary()+"\n"+checkNewEntry(dir, res), nil)
		},
	}
	cmd.Flags().StringVar(&layer, "layer", "", "capa de visibilidad (por defecto la más restrictiva)")
	cmd.Flags().StringVar(&title, "title", "", "título de la entrada (una línea, afirmativo)")
	cmd.Flags().BoolVar(&noEdit, "no-edit", false, "no abrir el editor")
	return cmd
}

// newResult is an entry created by runNew.
type newResult struct {
	ID, Section, Layer string
	// Path is absolute; Rel is relative to the project directory.
	Path, Rel string
}

func (r *newResult) summary() string {
	return fmt.Sprintf("✔ Entrada %s creada en %s (capa %s)", r.ID, r.Rel, r.Layer)
}

func runNew(dir, section, layer, title string) (*newResult, error) {
	w, st, err := openWorkspace(dir)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	author, err := w.Identity()
	if err != nil {
		return nil, err
	}
	if layer == "" {
		layer = w.Config.Layers[len(w.Config.Layers)-1]
	}
	id, path, err := bitpkg.CreateEntry(dir, w.Config, w.Settings, bitpkg.NewEntryOptions{
		Section: section, Layer: layer, Title: title, Author: author,
	})
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		rel = path
	}
	return &newResult{ID: id, Section: section, Layer: layer, Path: path, Rel: filepath.ToSlash(rel)}, nil
}

// checkNewEntry validates the entry after editing and describes the result.
func checkNewEntry(dir string, r *newResult) string {
	cfg, err := bitpkg.LoadConfig(dir)
	if err != nil {
		return "⚠ " + err.Error()
	}
	data, err := os.ReadFile(r.Path)
	if errors.Is(err, os.ErrNotExist) {
		return "⚠ El archivo ya no existe; no se creó ninguna entrada."
	}
	if err != nil {
		return "⚠ " + err.Error()
	}
	e, err := bitpkg.ParseEntry(data)
	if err == nil {
		err = e.Validate(cfg, filepath.Base(filepath.Dir(r.Path)), filepath.Base(r.Path))
	}
	if err != nil {
		return fmt.Sprintf("⚠ La entrada no es válida: %v\n  Corrígela en %s antes de proponerla.", err, r.Rel)
	}
	if e.Title == bitpkg.NewEntryTitle {
		return "⚠ La entrada conserva el título de la plantilla; cámbialo por uno específico y afirmativo."
	}
	return fmt.Sprintf("✔ Formato válido: %q\nSiguiente paso: bita propose -m \"...\"", e.Title)
}

// editorCommand returns the user's editor ($VISUAL, then $EDITOR) or "".
func editorCommand() string {
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if e := strings.TrimSpace(os.Getenv(v)); e != "" {
			return e
		}
	}
	return ""
}

// runEditor opens path in editor, which may include arguments (e.g.
// "code --wait"), attached to the terminal.
func runEditor(editor, path string, stdout, stderr io.Writer) error {
	parts := strings.Fields(editor)
	c := exec.Command(parts[0], append(parts[1:], path)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, stdout, stderr
	return c.Run()
}

// --- supersede --------------------------------------------------------------

func newSupersedeCmd() *cobra.Command {
	var by, reason string
	cmd := &cobra.Command{
		Use:   "supersede <id> --by <id>",
		Short: "Marca una entrada como reemplazada por otra",
		Long: `Marca la entrada <id> como 'superseded' (reemplazada) y registra en la entrada
indicada por --by que la reemplaza (campo supersedes). La entrada reemplazada
no se borra: queda como historia, y con --reason se le agrega el motivo.

Ambas entradas deben existir; la que reemplaza debe estar vigente (active).
El cambio queda local hasta que lo envíes con bita propose, e implica un
incremento mayor de versión.`,
		Example: "  bita supersede tech-01J9X2 --by arch-01JD8K\n" +
			"  bita supersede tech-01J9X2 --by arch-01JD8K --reason \"Migramos la comunicación interna a gRPC\"",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runSupersede(dir, args[0], by, reason)
			return printResult(cmd, out, err)
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "ID de la entrada que reemplaza a <id>")
	cmd.Flags().StringVar(&reason, "reason", "", "motivo del reemplazo (se agrega a la entrada reemplazada)")
	_ = cmd.MarkFlagRequired("by")
	return cmd
}

func runSupersede(dir, id, by, reason string) (string, error) {
	cfg, err := bitpkg.LoadConfig(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("no hay un paquete de Bitácora en %s; ejecuta bita init", dir)
	}
	if err != nil {
		return "", err
	}
	settings, err := bitpkg.LoadSettings(dir)
	if err != nil {
		return "", err
	}
	res, err := bitpkg.Supersede(dir, cfg, settings, strings.TrimSpace(id), strings.TrimSpace(by), reason)
	if err != nil {
		return "", err
	}
	if !res.Changed {
		return fmt.Sprintf("✔ %s ya está reemplazada por %s; nada que hacer", id, by), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "✔ %s reemplazada por %s\n", id, by)
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "  ⇢ %s\t%s\tstatus: %s\t%s\n", id, res.Old.Section, res.Old.Status, res.Old.Title)
	fmt.Fprintf(tw, "  ~ %s\t%s\tsupersedes: %s\t%s\n", by, res.New.Section, strings.Join(res.New.Supersedes, ", "), res.New.Title)
	tw.Flush()
	b.WriteString("\nCambio local (incremento mayor de versión). Envíalo con bita propose -m \"...\".")
	return b.String(), nil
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

// errCheckFailed is returned after printing check's report when there are
// invalid entries.
var errCheckFailed = errors.New("hay entradas inválidas")

func newCheckCmd() *cobra.Command {
	var local bool
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Valida las entradas y busca conflictos semánticos",
		Long: `Ejecuta la validación local de todas las entradas (frontmatter válido, ID
único, sección y capa declaradas, supersedes apuntando a entradas existentes)
y avisa de incoherencias entre ellas (p. ej. una entrada reemplazada que sigue
vigente).

Luego hace una revisión semántica previa de las entradas nuevas o modificadas
respecto a la versión actual: para cada una busca entradas relacionadas en
todas las secciones (por tags, scope, sección y texto) y un revisor las
compara en busca de contradicciones, duplicados y refinamientos. Solo se
analiza lo que cambió, para mantener el costo bajo.

El revisor se configura en .bitacora/settings.json (review):
  provider       claude (por defecto), command o none
  model, effort  para claude (por defecto ` + review.DefaultModel + `, effort ` + review.DefaultEffort + `)
  command        programa externo que recibe y devuelve JSON (cualquier
                 proveedor o modelo local)
  minConfidence  alta, media (por defecto) o baja
  maxRelated     entradas relacionadas por entrada (por defecto 5)

Con claude, las credenciales vienen de ANTHROPIC_API_KEY o de ant auth login;
nunca de flags ni de settings.json. Sin credenciales, check hace la validación
local e indica que omitió la revisión semántica.

Los hallazgos son sugerencias: nunca se aplica una resolución sin aprobación
humana. check falla solo si hay entradas inválidas.`,
		Example: "  bita check\n  bita check --local",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			out, err := runCheck(ctx, dir, local, nil)
			if out != "" {
				if _, perr := fmt.Fprintln(cmd.OutOrStdout(), out); perr != nil {
					return perr
				}
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&local, "local", false, "solo validación local, sin revisión semántica")
	return cmd
}

// runCheck checks the package at dir. reviewer overrides the one configured
// in settings.json (tests); local skips the semantic review.
func runCheck(ctx context.Context, dir string, local bool, reviewer review.Reviewer) (string, error) {
	w, st, err := openWorkspace(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	rs := w.Settings.Review
	if rs == nil {
		rs = &bitpkg.ReviewSettings{}
	}
	opts := review.Options{Reviewer: reviewer, MinConfidence: rs.MinConfidence, MaxRelated: rs.MaxRelated}
	switch {
	case local:
		opts.Reviewer, opts.SkipReason = nil, "se pidió --local"
	case reviewer == nil:
		opts.Reviewer, opts.SkipReason = review.FromSettings(rs)
	}
	rep, err := review.Check(ctx, dir, w.Config, w.Settings, w.Repo, opts)
	if err != nil {
		return "", err
	}
	out := formatCheck(rep)
	if !rep.OK() {
		return out, errCheckFailed
	}
	return out, nil
}

var findingNames = map[review.Kind]string{
	review.Contradiction: "Posible contradicción",
	review.Duplicate:     "Posible duplicado",
	review.Refinement:    "Posible refinamiento",
}

func formatCheck(rep *review.Report) string {
	base := rep.Version
	if base == "" {
		base = "sin publicar"
	}
	var b strings.Builder
	if rep.OK() {
		fmt.Fprintf(&b, "✔ Formato válido (%d entradas)\n", rep.Entries)
	} else {
		fmt.Fprintf(&b, "✘ Entradas inválidas (%d):\n", len(rep.Problems))
		for _, p := range rep.Problems {
			fmt.Fprintf(&b, "  %s\n", p.Error())
		}
	}
	if len(rep.Warnings) > 0 {
		fmt.Fprintf(&b, "\n⚠ Avisos (%d):\n", len(rep.Warnings))
		for _, wmsg := range rep.Warnings {
			fmt.Fprintf(&b, "  %s\n", wmsg)
		}
	}

	b.WriteString("\n")
	switch {
	case len(rep.Changed) == 0:
		fmt.Fprintf(&b, "Sin entradas nuevas ni modificadas respecto a la versión actual (%s): nada que revisar semánticamente.", base)
		return b.String()
	case rep.Skipped != "":
		fmt.Fprintf(&b, "⚠ Revisión semántica omitida: %s\n", rep.Skipped)
		fmt.Fprintf(&b, "  %d entrada(s) cambiada(s) respecto a %s; %d con entradas relacionadas por revisar.", len(rep.Changed), base, len(rep.Items))
		return b.String()
	}
	related := 0
	entries := map[string]*bitpkg.Entry{}
	for _, it := range rep.Items {
		related += len(it.Related)
		entries[it.Entry.ID] = it.Entry
		for _, r := range it.Related {
			entries[r.ID] = r
		}
	}
	fmt.Fprintf(&b, "Revisión semántica (%s) contra la versión %s: %d entrada(s) cambiada(s), %d comparación(es)\n",
		rep.Reviewer, base, len(rep.Changed), related)
	if len(rep.Findings) == 0 {
		b.WriteString("✔ Sin hallazgos")
	}
	for i, f := range rep.Findings {
		if i > 0 {
			b.WriteString("\n")
		}
		rel := entries[f.Related]
		fmt.Fprintf(&b, "⚠ %s entre %s y %s (%s), confianza %s:\n", findingNames[f.Kind], f.Entry, f.Related, rel.Section, f.Confidence)
		fmt.Fprintf(&b, "  %q\n", rel.Title)
		fmt.Fprintf(&b, "  %s\n", f.Explanation)
		fmt.Fprintf(&b, "  Sugerencia: %s\n", f.Suggestion)
	}
	if rep.Hidden > 0 {
		fmt.Fprintf(&b, "\n(%d hallazgo(s) de menor confianza ocultos; ajusta review.minConfidence en %s)", rep.Hidden, bitpkg.SettingsFile)
	}
	if len(rep.Findings) > 0 {
		b.WriteString("\nLos hallazgos son sugerencias: decide tú si cambias algo.")
	}
	return strings.TrimRight(b.String(), "\n")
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

// errResolveCancelled means the user left resolve before finishing.
var errResolveCancelled = errors.New("resolución cancelada; no se cambió nada")

func newResolveCmd() *cobra.Command {
	var keep []string
	cmd := &cobra.Command{
		Use:   "resolve",
		Short: "Resuelve conflictos de forma interactiva, entrada por entrada",
		Long: `Resuelve los conflictos estructurales de la propuesta en curso con la versión
actual: entradas que la propuesta y la versión actual modificaron desde la
base de la propuesta (los reporta bita sync).

Para cada entrada muestra en qué difieren y te deja elegir:
  [p] la versión de la propuesta
  [a] la versión actual (descarta tu cambio en esa entrada)
  [c] combinarlas en el editor ($VISUAL o $EDITOR), partiendo de ambas
      versiones con marcadores de conflicto; al guardar se valida la entrada

Nada cambia hasta decidir todas: entonces integra la versión actual en la
propuesta, que queda basada en ella, y registra cada decisión en la
auditoría de la propuesta. Si cancelas (q), no se cambia nada.

Sin terminal, indica las decisiones con --keep: "propuesta" o "actual" para
todas, o <id>=propuesta|actual por entrada (repetible).`,
		Example: "  bita resolve\n" +
			"  bita resolve --keep actual\n" +
			"  bita resolve --keep arch-01JD8K=propuesta --keep tech-01J9X2=actual",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			ui := &resolveUI{in: bufio.NewReader(cmd.InOrStdin()), out: cmd.OutOrStdout(), interactive: isTerminal(os.Stdin)}
			if editor := editorCommand(); editor != "" {
				ui.edit = func(path string) error { return runEditor(editor, path, cmd.OutOrStdout(), cmd.ErrOrStderr()) }
			}
			out, err := runResolve(dir, keep, ui)
			return printResult(cmd, out, err)
		},
	}
	cmd.Flags().StringArrayVar(&keep, "keep", nil, `decisión sin preguntar: "propuesta", "actual" o <id>=propuesta|actual`)
	return cmd
}

// resolveUI is how resolve talks to the person. edit opens a file in their
// editor (nil when none is configured).
type resolveUI struct {
	in          *bufio.Reader
	out         io.Writer
	interactive bool
	edit        func(path string) error
}

// isTerminal reports whether f is a character device (an interactive terminal).
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func runResolve(dir string, keep []string, ui *resolveUI) (string, error) {
	w, st, err := openWorkspace(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	s, err := w.Conflicts()
	if err != nil {
		return "", err
	}
	p := s.Proposal
	switch {
	case s.UpToDate:
		return fmt.Sprintf("✔ La propuesta %s ya está basada en la versión actual (%s); no hay conflictos.", p.ID(), s.Version), nil
	case len(s.Conflicts) == 0:
		return fmt.Sprintf("✔ La propuesta %s no tiene conflictos con la versión %s; actualízala con bita sync.", p.ID(), s.Version), nil
	}

	choices, err := parseKeep(s, keep)
	if err != nil {
		return "", err
	}
	var pending []*proposal.Conflict
	for _, c := range s.Conflicts {
		if _, ok := choices[c.Path]; !ok {
			pending = append(pending, c)
		}
	}
	if len(pending) > 0 && !ui.interactive {
		labels := make([]string, len(pending))
		for i, c := range pending {
			labels[i] = c.Label()
		}
		return "", fmt.Errorf("faltan conflictos por resolver: %s\nEjecuta bita resolve en una terminal o decide con --keep <id>=propuesta|actual", strings.Join(labels, ", "))
	}
	if len(pending) > 0 {
		fmt.Fprintf(ui.out, "La propuesta %s tiene %d conflicto(s) estructural(es) con la versión %s.\n", p.ID(), len(s.Conflicts), s.Version)
		for i, c := range pending {
			r, err := promptConflict(w, c, i+1, len(pending), ui)
			if err != nil {
				return "", err
			}
			choices[c.Path] = r
		}
		fmt.Fprintln(ui.out)
	}

	res, err := w.Resolve(s, choices)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "✔ Conflictos resueltos; la propuesta %s quedó basada en la versión %s\n", p.ID(), res.Version)
	b.WriteString("\nDecisiones:\n")
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, r := range res.Resolved {
		fmt.Fprintf(tw, "  %s\t%s\n", r.Label, r.Choice)
	}
	tw.Flush()
	writeChanges(&b, res.Changes)
	fmt.Fprintf(&b, "\nCuando esté lista, apruébala con: bita approve %s", p.ID())
	return b.String(), nil
}

// parseKeep turns --keep values into resolutions keyed by conflict path.
func parseKeep(s *proposal.ResolveSession, keep []string) (map[string]proposal.Resolution, error) {
	choices := map[string]proposal.Resolution{}
	byLabel := map[string]*proposal.Conflict{}
	labels := make([]string, len(s.Conflicts))
	for i, c := range s.Conflicts {
		byLabel[c.Label()] = c
		labels[i] = c.Label()
	}
	parseChoice := func(v string) (proposal.Choice, error) {
		switch ch := proposal.Choice(strings.TrimSpace(v)); ch {
		case proposal.KeepProposal, proposal.KeepCurrent:
			return ch, nil
		}
		return "", fmt.Errorf("--keep %q inválido: usa %s o %s (combinar solo es interactivo)", v, proposal.KeepProposal, proposal.KeepCurrent)
	}
	var all proposal.Choice
	for _, k := range keep {
		label, val, perEntry := strings.Cut(k, "=")
		if !perEntry {
			ch, err := parseChoice(k)
			if err != nil {
				return nil, err
			}
			all = ch
			continue
		}
		ch, err := parseChoice(val)
		if err != nil {
			return nil, err
		}
		c, ok := byLabel[strings.TrimSpace(label)]
		if !ok {
			return nil, fmt.Errorf("--keep: %q no está en conflicto (conflictos: %s)", label, strings.Join(labels, ", "))
		}
		choices[c.Path] = proposal.Resolution{Choice: ch}
	}
	if all != "" {
		for _, c := range s.Conflicts {
			if _, ok := choices[c.Path]; !ok {
				choices[c.Path] = proposal.Resolution{Choice: all}
			}
		}
	}
	return choices, nil
}

// promptConflict shows one conflict and asks until there is a valid decision.
func promptConflict(w *proposal.Workspace, c *proposal.Conflict, n, total int, ui *resolveUI) (proposal.Resolution, error) {
	where := c.Section
	if where == "" {
		where = "paquete"
	}
	fmt.Fprintf(ui.out, "\nConflicto %d/%d: %s (%s)\n", n, total, c.Label(), where)
	fmt.Fprintf(ui.out, "  %s\n", c.Describe())
	fmt.Fprintf(ui.out, "  %-15s %s\n", proposal.ProposalLabel+":", sideSummary(c.Proposal))
	fmt.Fprintf(ui.out, "  %-15s %s\n", proposal.CurrentLabel+":", sideSummary(c.Current))
	if h := conflictHunks(c.Merged); h != "" {
		fmt.Fprintf(ui.out, "\n%s\n", h)
	}
	combined := c.Merged
	for {
		fmt.Fprint(ui.out, "\n[p] propuesta  [a] versión actual  [c] combinar en el editor  [q] cancelar\n> ")
		line, err := ui.in.ReadString('\n')
		if err != nil && line == "" {
			return proposal.Resolution{}, errResolveCancelled
		}
		var r proposal.Resolution
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "p", "propuesta":
			r.Choice = proposal.KeepProposal
		case "a", "actual":
			r.Choice = proposal.KeepCurrent
		case "c", "combinar":
			if ui.edit == nil {
				fmt.Fprintln(ui.out, "⚠ No hay editor configurado ($VISUAL o $EDITOR); elige una versión o configura uno.")
				continue
			}
			edited, err := editCombined(c, combined, ui.edit)
			if err != nil {
				fmt.Fprintf(ui.out, "⚠ %v\n", err)
				continue
			}
			combined = edited // a retry starts from the last edit
			r = proposal.Resolution{Choice: proposal.Combine, Content: edited}
		case "q", "cancelar":
			return proposal.Resolution{}, errResolveCancelled
		default:
			fmt.Fprintln(ui.out, "⚠ Responde p, a, c o q.")
			continue
		}
		content, err := c.Content(r.Choice, r.Content)
		if err == nil {
			err = w.CheckResolution(c, content)
		}
		if err != nil {
			fmt.Fprintf(ui.out, "⚠ Esa versión no es válida: %v\n", err)
			continue
		}
		fmt.Fprintf(ui.out, "✔ %s: %s\n", c.Label(), r.Choice)
		return r, nil
	}
}

// editCombined lets the person edit start in their editor and returns the result.
func editCombined(c *proposal.Conflict, start []byte, edit func(string) error) ([]byte, error) {
	name := strings.NewReplacer("/", "-", "\\", "-").Replace(c.Label())
	f, err := os.CreateTemp("", "bita-resolve-*-"+name)
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, werr := f.Write(start)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return nil, werr
	}
	if err := edit(f.Name()); err != nil {
		return nil, fmt.Errorf("el editor falló: %w", err)
	}
	return os.ReadFile(f.Name())
}

// sideSummary describes one side of a conflict in a line.
func sideSummary(content []byte) string {
	if content == nil {
		return "(eliminada)"
	}
	if e, err := bitpkg.ParseEntry(content); err == nil {
		return fmt.Sprintf("%q (status %s, capa %s)", e.Title, e.Status, e.Layer)
	}
	return fmt.Sprintf("%d bytes", len(content))
}

// conflictHunks returns only the marked regions of a merged file, indented.
func conflictHunks(merged []byte) string {
	var b strings.Builder
	in := false
	for _, line := range strings.Split(string(merged), "\n") {
		if strings.HasPrefix(line, "<<<<<<<") {
			in = true
		}
		if in {
			b.WriteString("    " + line + "\n")
		}
		if strings.HasPrefix(line, ">>>>>>>") {
			in = false
		}
	}
	return strings.TrimRight(b.String(), "\n")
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
		Use:   "show [id]",
		Short: "Muestra la versión fijada y todo lo que consultó una sesión",
		Long: `Reconstruye qué contexto tenía un agente: la versión y el commit que fijó
su sesión, qué capas podía leer y cada consulta que hizo, con las entradas que
recibió. El id de sesión aparece en el índice (línea Bita-Session) y en
bita session list. Sin id, muestra la sesión más reciente.`,
		Example: "  bita session show ses_abcd1234efgh5678\n  bita session show",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runSessionShow(dir, optionalArg(args))
			return printResult(cmd, out, err)
		},
	})
	cmd.AddCommand(newSessionListCmd())
	return cmd
}

func runSessionShow(dir, id string) (string, error) {
	_, st, err := openPackage(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	if id == "" {
		latest, err := st.ListSessions("", time.Time{}, 1)
		if err != nil {
			return "", err
		}
		if len(latest) == 0 {
			return "", fmt.Errorf("no hay sesiones registradas")
		}
		id = latest[0].ID
	}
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
