// Package editor finds the programs that can open an entry and opens files in
// the one the user chose. An editor is an argv; two names are special:
// "system" (the OS default app) and "obsidian" (obsidian:// URI).
package editor

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	System   = "system"
	Obsidian = "obsidian"
)

// Candidate is an editor found on this machine.
type Candidate struct {
	Label string
	Argv  []string
}

// Detect lists the editors available here: VS Code and Obsidian when found,
// $VISUAL/$EDITOR, and the system default app.
func Detect() []Candidate {
	var c []Candidate
	for _, p := range known {
		if bin := p.find(); bin != "" {
			c = append(c, Candidate{p.label, []string{bin}})
		}
	}
	if obsidianInstalled() {
		c = append(c, Candidate{"Obsidian", []string{Obsidian}})
	}
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if e := strings.Fields(os.Getenv(v)); len(e) > 0 {
			c = append(c, Candidate{"$" + v + " (" + strings.Join(e, " ") + ")", e})
			break
		}
	}
	return append(c, Candidate{"Aplicación predeterminada del sistema", []string{System}})
}

// known are the Markdown-capable programs looked for, by name in PATH and, on
// Windows, in their usual install folders.
// shortcut: no macOS .app bundles (they would need `open -a`); use bita editor set.
var known = []program{
	{"Visual Studio Code", []string{"code"}, nil},
	{"Cursor", []string{"cursor"}, nil},
	{"VSCodium", []string{"codium"}, nil},
	{"Zed", []string{"zed"}, nil},
	{"Sublime Text", []string{"subl"}, []string{`Sublime Text\subl.exe`}},
	{"Notepad++", []string{"notepad++"}, []string{`Notepad++
otepad++.exe`}},
	{"Typora", []string{"typora"}, []string{`Typora\Typora.exe`, `Programs\Typora\Typora.exe`}},
	{"MarkText", []string{"marktext"}, []string{`Programs\MarkText\MarkText.exe`}},
}

type program struct {
	label string
	bins  []string
	win   []string // relative to %ProgramFiles% or %LOCALAPPDATA%
}

// find returns the command to run the program, or "" when it is not installed.
func (p program) find() string {
	for _, b := range p.bins {
		if _, err := exec.LookPath(b); err == nil {
			return b
		}
	}
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
			for _, rel := range p.win {
				if root == "" {
					continue
				}
				if f := filepath.Join(root, rel); fileExists(f) {
					return f
				}
			}
		}
	}
	return ""
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func obsidianInstalled() bool {
	switch runtime.GOOS {
	case "windows":
		_, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Obsidian", "Obsidian.exe"))
		return err == nil
	case "darwin":
		_, err := os.Stat("/Applications/Obsidian.app")
		return err == nil
	}
	_, err := exec.LookPath("obsidian")
	return err == nil
}

// Name describes argv for messages.
func Name(argv []string) string { return strings.Join(argv, " ") }

// Open opens path with argv. Program editors run attached to the terminal so
// terminal editors (vim) work.
func Open(argv []string, path string) error {
	if len(argv) == 0 {
		return fmt.Errorf("no hay editor configurado")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	switch argv[0] {
	case System:
		return openSystem(abs)
	case Obsidian:
		// shortcut: Obsidian only opens files inside a registered vault and
		// ignores dot-folders like .bitacora; add the vault by hand if it fails.
		return openSystem("obsidian://open?path=" + url.QueryEscape(abs))
	}
	c := exec.Command(argv[0], append(argv[1:], abs)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func openSystem(target string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		c = exec.Command("open", target)
	default:
		c = exec.Command("xdg-open", target)
	}
	return c.Start()
}
