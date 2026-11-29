package bitpkg

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/version"
)

// CloneBranch is the branch a clone checks out: the package's current version.
const CloneBranch = "main"

var (
	// ErrAlreadyPackage means the directory already has a package.
	ErrAlreadyPackage = errors.New("ya hay un paquete de Bitácora")
	// ErrNotPackage means a cloned repository is not a Bitácora package.
	ErrNotPackage = errors.New("el origen no es un paquete de Bitácora")
	// ErrCredentialsInURL means the source URL embeds credentials.
	ErrCredentialsInURL = errors.New("el origen no debe llevar credenciales en la URL; usa SSH o un helper de credenciales de git (git config credential.helper)")
)

// CloneResult describes a cloned package.
type CloneResult struct {
	Config   *Config
	Settings *Settings
	// Latest is the highest published version ("" if none is published yet).
	Latest string
	// Entries counts the valid entries in the work tree.
	Entries int
	// Problems are invalid entry files found in the clone.
	Problems []Problem
	// CreatedSettings reports whether settings.json was missing and was written
	// with defaults (a pending change in the package).
	CreatedSettings bool
	// Project describes the project's code repo; only inspected.
	Project ProjectRepo
}

// Clone downloads the package at source (a git URL or a local path) into
// root/.bitacora/, its own repository, independent from any project repo
// around root, which is only inspected.
func Clone(root, source string) (*CloneResult, error) {
	if err := git.Available(); err != nil {
		return nil, err
	}
	if err := checkSource(source); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	pkgDir := PackagePath(root)
	if entries, err := os.ReadDir(pkgDir); err == nil && len(entries) > 0 {
		return nil, fmt.Errorf("%w en %s; actualízalo con bita sync", ErrAlreadyPackage, pkgDir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	createdRoot, err := ensureDir(root)
	if err != nil {
		return nil, err
	}
	cleanup := func() {
		os.RemoveAll(pkgDir)
		if createdRoot {
			os.Remove(root)
		}
	}

	repo, err := git.Clone(source, pkgDir, CloneBranch)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("no se pudo clonar el paquete: %w", err)
	}
	cfg, err := LoadConfig(root)
	if err != nil {
		cleanup()
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w (falta %s en la rama %s)", ErrNotPackage, ConfigFile, CloneBranch)
		}
		return nil, fmt.Errorf("%w: %v", ErrNotPackage, err)
	}
	res := &CloneResult{Config: cfg}

	settings, err := LoadSettings(root)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		settings = DefaultSettings()
		if err := SaveSettings(root, settings); err != nil {
			return nil, err
		}
		res.CreatedSettings = true
	default:
		cleanup()
		return nil, fmt.Errorf("%w: %v", ErrNotPackage, err)
	}
	res.Settings = settings

	if err := inheritIdentity(repo, root); err != nil {
		return nil, err
	}
	if err := ensureStateExcluded(root); err != nil {
		return nil, err
	}

	tags, err := repo.Tags()
	if err != nil {
		return nil, err
	}
	latest, _ := version.ParseRange("latest")
	if v, _, ok := version.Highest(latest, tags); ok {
		res.Latest = v.String()
	}
	set, err := LoadEntries(root, cfg, settings)
	if err != nil {
		return nil, err
	}
	res.Entries, res.Problems = len(set.ByID), set.Problems

	if res.Project, _, err = inspectProject(root); err != nil {
		return nil, err
	}
	return res, nil
}

// checkSource rejects sources with embedded credentials: git would store
// them in .git/config in plain text.
func checkSource(source string) error {
	if strings.TrimSpace(source) == "" {
		return errors.New("indica el origen del paquete (URL git o ruta)")
	}
	if strings.HasPrefix(source, "-") {
		return fmt.Errorf("origen %q inválido", source)
	}
	if !strings.Contains(source, "://") {
		return nil // local path or scp-like ssh (git@host:org/repo)
	}
	u, err := url.Parse(source)
	if err != nil {
		return fmt.Errorf("origen inválido: %w", err)
	}
	if u.User == nil {
		return nil
	}
	if _, hasPass := u.User.Password(); hasPass {
		return ErrCredentialsInURL
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		return ErrCredentialsInURL // a user part over http(s) is usually a token
	}
	return nil
}

// RedactSource returns source safe to print: without any user info.
func RedactSource(source string) string {
	if !strings.Contains(source, "://") {
		return source
	}
	u, err := url.Parse(source)
	if err != nil || u.User == nil {
		return source
	}
	u.User = nil
	return u.String()
}

// ensureDir creates dir if missing and reports whether it did.
func ensureDir(dir string) (bool, error) {
	ok, err := exists(dir)
	if err != nil || ok {
		return false, err
	}
	return true, os.MkdirAll(dir, 0o755)
}

// ensureStateExcluded keeps the local state folder out of a cloned package
// repo whose .gitignore does not ignore it, using .git/info/exclude so the
// clone starts without pending changes.
func ensureStateExcluded(root string) error {
	data, err := os.ReadFile(filepath.Join(PackagePath(root), PackageIgnoreFile))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if hasLine(string(data), stateIgnoreLine) {
		return nil
	}
	exclude := filepath.Join(PackagePath(root), ".git", "info", "exclude")
	data, err = os.ReadFile(exclude)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if hasLine(string(data), stateIgnoreLine) {
		return nil
	}
	text := string(data)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return writeFile(exclude, []byte(text+stateIgnoreLine+"\n"))
}

func hasLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}
