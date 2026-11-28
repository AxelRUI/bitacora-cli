package bitpkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

// newDir creates an empty directory with the given name.
func newDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitCount(t *testing.T, dir string) int {
	t.Helper()
	return len(strings.Split(gitOut(t, dir, "log", "--format=%H"), "\n"))
}

// pkgDir returns the package repo's work tree (.bitacora/) for a project dir.
func pkgDir(dir string) string { return filepath.Join(dir, ".bitacora") }

func mustInit(t *testing.T, dir, name string) *InitResult {
	t.Helper()
	res, err := Init(dir, name)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	return res
}

func TestInitEmptyDir(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	res := mustInit(t, dir, "")

	if !res.CreatedConfig || !res.CreatedSettings || !res.CreatedRepo || !res.Committed {
		t.Fatalf("unexpected result: %+v", res)
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "pagos" {
		t.Fatalf("name %q, want the directory name", cfg.Name)
	}
	for _, s := range DefaultSections {
		if _, err := os.Stat(filepath.Join(dir, ".bitacora", "context", s, ".gitkeep")); err != nil {
			t.Fatalf("missing section %s: %v", s, err)
		}
	}
	if commitCount(t, pkgDir(dir)) != 1 {
		t.Fatal("want exactly one commit")
	}
	msg := gitOut(t, pkgDir(dir), "log", "-1", "--format=%B")
	if !strings.HasPrefix(msg, "init: paquete pagos") || !strings.Contains(msg, "Bita-Type: init") {
		t.Fatalf("unexpected commit message: %q", msg)
	}
	// Nothing outside .bitacora/: not even a .git at the project root.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != ".bitacora" {
			t.Fatalf("unexpected file at root: %s", e.Name())
		}
	}
	if res.Project.Found {
		t.Fatal("project has no repo")
	}
	// The local state folder (sessions, tokens, audit) is never committed.
	if !res.UpdatedIgnore {
		t.Fatal("package .gitignore not written")
	}
	if ignored := gitOut(t, pkgDir(dir), "check-ignore", "state/bita.db"); strings.TrimSpace(ignored) != "state/bita.db" {
		t.Fatalf("state/ not ignored by the package repo: %q", ignored)
	}
	if again := mustInit(t, dir, ""); again.UpdatedIgnore {
		t.Fatal(".gitignore rewritten on a second init")
	}
}

func TestInitIsIdempotent(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	mustInit(t, dir, "")
	res := mustInit(t, dir, "")
	if res.Changed() || !res.AlreadyInitialized() {
		t.Fatalf("second run should not change anything: %+v", res)
	}
	if commitCount(t, pkgDir(dir)) != 1 {
		t.Fatal("want no new commits")
	}
	// Passing the same explicit name again is also valid.
	mustInit(t, dir, "pagos")
}

func TestInitRecreatesMissingSection(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	mustInit(t, dir, "")
	if err := os.RemoveAll(filepath.Join(dir, ".bitacora", "context", "convenciones")); err != nil {
		t.Fatal(err)
	}
	gitOut(t, pkgDir(dir), "commit", "-qam", "remove convenciones")

	res := mustInit(t, dir, "")
	if len(res.CreatedSections) != 1 || res.CreatedSections[0] != "convenciones" || !res.Committed {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestInitCustomContextDir(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	if err := SaveSettings(dir, &Settings{ContextDir: "docs/ctx"}); err != nil {
		t.Fatal(err)
	}
	mustInit(t, dir, "")
	if _, err := os.Stat(filepath.Join(dir, ".bitacora", "docs", "ctx", "arquitectura")); err != nil {
		t.Fatalf("section not created in custom contextDir: %v", err)
	}
}

func TestInitInvalidContextDir(t *testing.T) {
	setupGit(t)
	for _, d := range []string{"../outside", "/abs", ".", ""} {
		t.Run(d, func(t *testing.T) {
			dir := newDir(t, "pagos")
			path := filepath.Join(dir, ".bitacora", "settings.json")
			_ = os.MkdirAll(filepath.Dir(path), 0o755)
			_ = os.WriteFile(path, []byte(`{"contextDir": "`+d+`"}`), 0o644)
			if _, err := Init(dir, ""); err == nil {
				t.Fatalf("want error for contextDir %q", d)
			}
		})
	}
}

func TestInitNames(t *testing.T) {
	setupGit(t)

	t.Run("differs from existing", func(t *testing.T) {
		dir := newDir(t, "pagos")
		mustInit(t, dir, "")
		if _, err := Init(dir, "otro"); err == nil {
			t.Fatal("want error on rename")
		}
	})
	t.Run("invalid explicit name", func(t *testing.T) {
		if _, err := Init(newDir(t, "pagos"), "Pagos X"); err == nil {
			t.Fatal("want error for invalid name")
		}
	})
	t.Run("invalid directory without name", func(t *testing.T) {
		if _, err := Init(newDir(t, "Mi Proyecto"), ""); err == nil {
			t.Fatal("want error for invalid directory name")
		}
	})
	t.Run("explicit name over invalid directory", func(t *testing.T) {
		res := mustInit(t, newDir(t, "Mi Proyecto"), "pagos")
		if res.Config.Name != "pagos" {
			t.Fatalf("name %q", res.Config.Name)
		}
	})
}

// newProject creates a project dir with its own git repo and a staged main.go.
func newProject(t *testing.T) string {
	t.Helper()
	dir := newDir(t, "proyecto")
	gitOut(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "add", "main.go")
	return dir
}

func TestInitInsideExistingProject(t *testing.T) {
	setupGit(t)
	dir := newProject(t)

	res := mustInit(t, dir, "")
	if !res.CreatedRepo || !res.Committed {
		t.Fatalf("want the package's own repo created and committed: %+v", res)
	}
	if !res.Project.Found || res.Project.TracksPackage || !res.Project.NeedsIgnore() {
		t.Fatalf("unexpected project state: %+v", res.Project)
	}

	// The package repo is independent: rooted at .bitacora/, without project files.
	if top := gitOut(t, pkgDir(dir), "rev-parse", "--show-toplevel"); top != pkgDir(dir) {
		t.Fatalf("package repo toplevel %q, want %q", top, pkgDir(dir))
	}
	files := gitOut(t, pkgDir(dir), "ls-files")
	if strings.Contains(files, "main.go") || !strings.Contains(files, "config.yml") {
		t.Fatalf("package repo files: %s", files)
	}

	// The project repo is untouched: no commits, main.go still staged, and
	// .bitacora/ only shows up as untracked.
	if _, err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "-q", "HEAD").Output(); err == nil {
		t.Fatal("init must not commit to the project repo")
	}
	st := gitOut(t, dir, "status", "--porcelain")
	if !strings.Contains(st, "A  main.go") || !strings.Contains(st, "?? .bitacora/") {
		t.Fatalf("project status:\n%s", st)
	}
}

func TestInitIgnoresInheritedGitDir(t *testing.T) {
	setupGit(t)
	dir := newProject(t)
	// As if bita ran from a project's git hook.
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))

	mustInit(t, dir, "")

	// Unset them again (t.Setenv restores them at the end) to inspect both repos.
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_WORK_TREE")
	os.Unsetenv("GIT_INDEX_FILE")
	if commitCount(t, pkgDir(dir)) != 1 {
		t.Fatal("want one commit in the package repo")
	}
	if st := gitOut(t, dir, "status", "--porcelain"); !strings.Contains(st, "A  main.go") || strings.Contains(st, "config.yml") {
		t.Fatalf("project index modified:\n%s", st)
	}
}

func TestInitInheritsProjectIdentity(t *testing.T) {
	setupGit(t)
	// No identity anywhere except the project's local config.
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		os.Unsetenv(k)
	}
	t.Setenv("EMAIL", "")
	dir := newProject(t)
	gitOut(t, dir, "config", "user.name", "Ana")
	gitOut(t, dir, "config", "user.email", "ana@example.com")

	res := mustInit(t, dir, "")
	if !res.Committed {
		t.Fatalf("want a commit: %+v", res)
	}
	if author := gitOut(t, pkgDir(dir), "log", "-1", "--format=%an <%ae>"); author != "Ana <ana@example.com>" {
		t.Fatalf("author %q", author)
	}
}

func TestInitProjectIgnoresPackage(t *testing.T) {
	setupGit(t)
	dir := newProject(t)
	if err := os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("/.bitacora/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := mustInit(t, dir, "")
	if !res.Project.Found || !res.Project.IgnoresPackage || res.Project.NeedsIgnore() {
		t.Fatalf("unexpected project state: %+v", res.Project)
	}
}

func TestInitProjectStillTracksPackage(t *testing.T) {
	setupGit(t)
	dir := newProject(t)
	// A package created before .bitacora/ had its own repo, committed in the project.
	if err := SaveConfig(dir, NewConfig("proyecto")); err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "add", ".bitacora")
	gitOut(t, dir, "commit", "-qm", "old package")

	res := mustInit(t, dir, "")
	if !res.CreatedRepo || !res.Project.TracksPackage {
		t.Fatalf("unexpected result: %+v", res)
	}
	if commitCount(t, dir) != 1 {
		t.Fatal("project repo must not get new commits")
	}
}

func TestInitCountsFilesWithoutProjectRepo(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "proyecto")
	for _, f := range []string{"main.go", "pkg/a.go", ".gitignore"} {
		p := filepath.Join(dir, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := mustInit(t, dir, "")
	if res.Project.Found || res.ProjectFiles != 2 || !res.NeedsBootstrap() {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestInitCreatesGuide(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	res := mustInit(t, dir, "")
	if !res.CreatedGuide {
		t.Fatal("want guide created")
	}
	data, err := os.ReadFile(filepath.Join(dir, ".bitacora", "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	guide := string(data)
	for _, want := range []string{"`pagos`", ".bitacora/context/arquitectura/", "`arch`", "supersedes:", "Arranque"} {
		if !strings.Contains(guide, want) {
			t.Fatalf("guide does not contain %q", want)
		}
	}
	if files := gitOut(t, pkgDir(dir), "show", "--name-only", "--format=", "HEAD"); !strings.Contains(files, "AGENTS.md") {
		t.Fatalf("guide not committed: %s", files)
	}
	if res.NeedsBootstrap() {
		t.Fatal("empty dir should not need bootstrap")
	}
}

func TestInitKeepsEditedGuide(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "pagos")
	mustInit(t, dir, "")
	path := filepath.Join(dir, ".bitacora", "AGENTS.md")
	if err := os.WriteFile(path, []byte("editada\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := mustInit(t, dir, "")
	if res.CreatedGuide {
		t.Fatal("guide should not be recreated")
	}
	if data, _ := os.ReadFile(path); string(data) != "editada\n" {
		t.Fatalf("guide overwritten: %q", data)
	}
}

func TestInitDetectsExistingCode(t *testing.T) {
	setupGit(t)
	dir := newDir(t, "proyecto")
	gitOut(t, dir, "init", "-q")
	for _, f := range []string{"main.go", "internal/x/x.go"} {
		p := filepath.Join(dir, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := mustInit(t, dir, "")
	if res.ProjectFiles != 2 || !res.ContextEmpty || !res.NeedsBootstrap() {
		t.Fatalf("unexpected result: %+v", res)
	}

	// Once an entry exists, bootstrap is no longer suggested.
	entry := filepath.Join(dir, ".bitacora", "context", "arquitectura", "arch-01.md")
	if err := os.WriteFile(entry, []byte("---\nid: arch-01\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res = mustInit(t, dir, "")
	if res.ContextEmpty || res.NeedsBootstrap() {
		t.Fatalf("unexpected result with entries: %+v", res)
	}
}

func TestRenderGuideCustomSections(t *testing.T) {
	cfg := NewConfig("pagos")
	cfg.Sections = append(cfg.Sections, "seguridad-datos")
	out, err := RenderGuide(cfg, &Settings{ContextDir: "docs/ctx"})
	if err != nil {
		t.Fatal(err)
	}
	g := string(out)
	for _, want := range []string{".bitacora/docs/ctx/seguridad-datos/", "`segu`", "Para las demás secciones (`seguridad-datos`)", "`interna`"} {
		if !strings.Contains(g, want) {
			t.Fatalf("guide does not contain %q", want)
		}
	}
}
