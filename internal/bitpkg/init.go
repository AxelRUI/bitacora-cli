package bitpkg

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/mothylag/bitacora-cli/internal/git"
)

// InitResult describes what Init did: what it created and what already existed.
type InitResult struct {
	Config   *Config
	Settings *Settings

	CreatedConfig   bool
	CreatedSettings bool
	CreatedGuide    bool
	// UpdatedIgnore reports whether .bitacora/.gitignore was created or
	// completed so the package repo ignores the local state folder.
	UpdatedIgnore bool
	// CreatedRepo reports whether the package repository (.bitacora/.git) was
	// created in this run.
	CreatedRepo bool
	// CreatedSections lists the sections whose folder was created in this run.
	CreatedSections []string
	// Committed reports whether a commit was created.
	Committed bool

	// ProjectFiles counts the project's files outside .bitacora/ (tracked or
	// untracked, not ignored). Non-zero means there is existing code to document.
	ProjectFiles int
	// ContextEmpty reports whether no section has entries yet.
	ContextEmpty bool

	// Project describes the project's own code repository, if any. Bitácora
	// only inspects it; it never writes to it.
	Project ProjectRepo
}

// ProjectRepo describes how the project's code repository relates to
// .bitacora/. Bitácora never modifies the project repo: these fields only
// drive advice printed to the user.
type ProjectRepo struct {
	// Found reports whether the project directory is inside a git repository.
	Found bool
	// TracksPackage reports whether the project repo tracks files under
	// .bitacora/ (e.g. from before the package had its own repo).
	TracksPackage bool
	// IgnoresPackage reports whether the project repo ignores .bitacora/.
	IgnoresPackage bool
}

// NeedsIgnore reports whether the project repo should be told to ignore
// .bitacora/: otherwise `git add .` would record it as an embedded repo.
func (p ProjectRepo) NeedsIgnore() bool { return p.Found && !p.IgnoresPackage }

// NeedsBootstrap reports whether the repo has code but the context is still
// empty, i.e. an agent should do the initial survey described in the guide.
func (r *InitResult) NeedsBootstrap() bool { return r.ProjectFiles > 0 && r.ContextEmpty }

// AlreadyInitialized reports whether the package existed before this run.
func (r *InitResult) AlreadyInitialized() bool { return !r.CreatedConfig }

// Changed reports whether this run modified anything.
func (r *InitResult) Changed() bool {
	return r.CreatedConfig || r.CreatedSettings || r.CreatedGuide || r.UpdatedIgnore || r.CreatedRepo || len(r.CreatedSections) > 0 || r.Committed
}

// Init sets up (or completes) a Bitácora package at root. It is idempotent:
// if the package already exists, it only creates what is missing.
//
// The package is versioned in its own git repository at .bitacora/.git,
// independent from the project's code repository (if any), which Init only
// inspects and never modifies.
//
// name is optional; when empty, the base name of root is used.
func Init(root, name string) (*InitResult, error) {
	if err := git.Available(); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	res := &InitResult{}

	// 1. Package config.
	cfg, err := LoadConfig(root)
	switch {
	case err == nil:
		if name != "" && name != cfg.Name {
			return nil, fmt.Errorf("el paquete ya está inicializado como %q; no se renombra a %q", cfg.Name, name)
		}
	case errors.Is(err, os.ErrNotExist):
		if name == "" {
			name = filepath.Base(root)
			if ValidateName(name) != nil {
				return nil, fmt.Errorf("el directorio %q no es un nombre de paquete válido; indícalo explícitamente: bita init <nombre>", name)
			}
		}
		if err := ValidateName(name); err != nil {
			return nil, err
		}
		cfg = NewConfig(name)
		if err := SaveConfig(root, cfg); err != nil {
			return nil, err
		}
		res.CreatedConfig = true
	default:
		return nil, err
	}
	res.Config = cfg

	// 2. Tool settings.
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
		return nil, err
	}
	res.Settings = settings

	// 3. The package's own git repository, at .bitacora/.git. It is never the
	// project's repo, even when .bitacora/ sits inside the project's work tree.
	repo, err := git.Open(PackagePath(root))
	if errors.Is(err, git.ErrNotRepo) {
		repo, err = git.Init(PackagePath(root))
		res.CreatedRepo = err == nil
	}
	if err != nil {
		return nil, err
	}

	// The package repo does not inherit the project repo's local config, so
	// an identity configured only there would make commits fail.
	if err := inheritIdentity(repo, root); err != nil {
		return nil, err
	}

	// 4. Section folders (only those declared in config.yml).
	ctxPath := settings.ContextPath(root)
	for _, section := range cfg.Sections {
		keep := filepath.Join(ctxPath, section, ".gitkeep")
		ok, err := exists(filepath.Dir(keep))
		if err != nil {
			return nil, err
		}
		if ok {
			continue
		}
		if err := writeFile(keep, nil); err != nil {
			return nil, err
		}
		res.CreatedSections = append(res.CreatedSections, section)
	}

	// 5. Guide for coding agents (never overwritten: the team may edit it).
	guide := GuidePath(root)
	ok, err := exists(guide)
	if err != nil {
		return nil, err
	}
	if !ok {
		data, err := RenderGuide(cfg, settings)
		if err != nil {
			return nil, err
		}
		if err := writeFile(guide, data); err != nil {
			return nil, err
		}
		res.CreatedGuide = true
	}

	// 5b. Local state (sessions, tokens, audit) never goes into the package repo.
	if res.UpdatedIgnore, err = ensureStateIgnored(root); err != nil {
		return nil, err
	}

	// 6. Project state (read-only): existing code, to suggest the initial
	// survey, and how the project's repo treats .bitacora/.
	if res.Project, res.ProjectFiles, err = inspectProject(root); err != nil {
		return nil, err
	}
	if res.ContextEmpty, err = ContextIsEmpty(root, cfg, settings); err != nil {
		return nil, err
	}

	// 7. Commit in the package repo. Everything in it belongs to Bitácora.
	if err := repo.Add("."); err != nil {
		return nil, err
	}
	staged, err := repo.HasStagedChanges()
	if err != nil {
		return nil, err
	}
	if staged {
		msg := fmt.Sprintf("init: paquete %s\n\nBita-Type: init", cfg.Name)
		if err := repo.Commit(msg); err != nil {
			return nil, err
		}
		res.Committed = true
	}

	return res, nil
}

// PackagePath returns the absolute path of .bitacora/ for the project at root:
// the work tree of the package's own repository.
func PackagePath(root string) string { return filepath.Join(root, Dir) }

// inspectProject looks at the project around .bitacora/ without modifying it:
// whether it has its own git repo, how that repo treats .bitacora/, and how
// many project files exist outside .bitacora/.
func inspectProject(root string) (ProjectRepo, int, error) {
	var p ProjectRepo
	proj, err := git.Discover(root)
	if errors.Is(err, git.ErrNotRepo) {
		n, err := countFiles(root)
		return p, n, err
	}
	if err != nil {
		return p, 0, err
	}
	p.Found = true
	if p.TracksPackage, err = proj.Tracks(Dir); err != nil {
		return p, 0, err
	}
	if p.IgnoresPackage, err = proj.Ignores(Dir + "/"); err != nil {
		return p, 0, err
	}
	files, err := proj.ListFiles()
	if err != nil {
		return p, 0, err
	}
	return p, len(projectFiles(files)), nil
}

// countFiles counts the files under root when the project has no git repo,
// skipping .bitacora/ and any .git directory.
func countFiles(root string) (int, error) {
	n := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (d.Name() == ".git" || path == PackagePath(root)) {
				return filepath.SkipDir
			}
			return nil
		}
		if rel, _ := filepath.Rel(root, path); !metaFiles[filepath.ToSlash(rel)] {
			n++
		}
		return nil
	})
	return n, err
}

// identityKeys are the git settings needed to commit.
var identityKeys = []string{"user.name", "user.email"}

// inheritIdentity copies the commit identity from the project's repo into the
// package repo's local config when the package repo has none (e.g. the user
// only configured it in the project's .git/config). The project repo is only
// read.
func inheritIdentity(pkg *git.Repo, root string) error {
	var missing []string
	for _, k := range identityKeys {
		v, err := pkg.Config(k)
		if err != nil {
			return err
		}
		if v == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	proj, err := git.Discover(root)
	if errors.Is(err, git.ErrNotRepo) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, k := range missing {
		v, err := proj.Config(k)
		if err != nil {
			return err
		}
		if v != "" {
			if err := pkg.SetLocalConfig(k, v); err != nil {
				return err
			}
		}
	}
	return nil
}
