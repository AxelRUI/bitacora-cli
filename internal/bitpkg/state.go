package bitpkg

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	// StateDir holds local runtime state (sessions, tokens, audit), relative to
	// .bitacora/. It is not context: the package repo ignores it.
	StateDir = "state"
	// PackageIgnoreFile is the package repo's .gitignore.
	PackageIgnoreFile = ".gitignore"
)

// stateIgnoreLine is the rule that keeps StateDir out of the package repo.
const stateIgnoreLine = "/" + StateDir + "/"

// StatePath returns the absolute path of the state folder for the project at root.
func StatePath(root string) string { return filepath.Join(root, Dir, StateDir) }

// ensureStateIgnored makes the package repo's .gitignore ignore StateDir.
// It reports whether the file was modified.
func ensureStateIgnored(root string) (bool, error) {
	path := filepath.Join(PackagePath(root), PackageIgnoreFile)
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == stateIgnoreLine {
			return false, nil
		}
	}
	text := string(data)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += "# Estado local de bita (sesiones, tokens, auditoría): no es contexto.\n" + stateIgnoreLine + "\n"
	return true, writeFile(path, []byte(text))
}
