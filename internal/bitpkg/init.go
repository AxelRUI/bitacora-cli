package bitpkg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mothylag/bitacora/internal/git"
)

// InitResult describes what Init did: what it created and what already existed.
type InitResult struct {
	Config   *Config
	Settings *Settings

	CreatedConfig   bool
	CreatedSettings bool
	CreatedRepo     bool
	// CreatedSections lists the sections whose folder was created in this run.
	CreatedSections []string
	// Committed reports whether a commit was created.
	Committed bool
}

// AlreadyInitialized reports whether the package existed before this run.
func (r *InitResult) AlreadyInitialized() bool { return !r.CreatedConfig }

// Changed reports whether this run modified anything.
func (r *InitResult) Changed() bool {
	return r.CreatedConfig || r.CreatedSettings || r.CreatedRepo || len(r.CreatedSections) > 0 || r.Committed
}

// Init sets up (or completes) a Bitácora package at root. It is idempotent:
// if the package already exists, it only creates what is missing. If root is
// already a git repo (e.g. the project's own), it reuses it and only commits
// .bitacora/.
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

	// 3. Git repository (reused if it already exists).
	repo, err := git.Open(root)
	if errors.Is(err, git.ErrNotRepo) {
		repo, err = git.Init(root)
		res.CreatedRepo = err == nil
	}
	if err != nil {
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

	// 5. Commit only .bitacora/, leaving the project's stage untouched.
	if err := repo.Add(Dir); err != nil {
		return nil, err
	}
	staged, err := repo.HasStagedChanges(Dir)
	if err != nil {
		return nil, err
	}
	if staged {
		msg := fmt.Sprintf("init: paquete %s\n\nBita-Type: init", cfg.Name)
		if err := repo.Commit(msg, Dir); err != nil {
			return nil, err
		}
		res.Committed = true
	}

	return res, nil
}
