package cli

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

// errCancelled is returned when the user leaves a selector without choosing.
var errCancelled = fmt.Errorf("cancelado")

// selectItem lets the user pick one of items with the arrow keys (up/down move,
// left/right or PgUp/PgDn change page, Enter chooses, q/Esc/Ctrl-C cancels).
// It returns the index of the chosen item. in and out must be the terminal.
func selectItem(in, out *os.File, title string, items []string, pageSize int) (int, error) {
	if len(items) == 0 {
		return 0, fmt.Errorf("no hay nada que elegir")
	}
	state, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return 0, err
	}
	defer term.Restore(int(in.Fd()), state)

	width := 80
	if w, h, err := term.GetSize(int(out.Fd())); err == nil {
		width = w
		if h > 4 && pageSize > h-4 {
			pageSize = h - 4
		}
	}
	cur, drawn := 0, 0
	buf := make([]byte, 8)
	for {
		drawn = drawPage(out, width, title, items, cur, pageSize, drawn)
		n, err := in.Read(buf)
		if err != nil {
			return 0, err
		}
		switch k := parseKey(buf[:n]); k {
		case keyUp:
			cur = (cur + len(items) - 1) % len(items)
		case keyDown:
			cur = (cur + 1) % len(items)
		case keyPrev:
			cur = max(cur-pageSize, 0)
		case keyNext:
			cur = min(cur+pageSize, len(items)-1)
		case keyEnter:
			clearLines(out, drawn)
			return cur, nil
		case keyQuit:
			clearLines(out, drawn)
			return 0, errCancelled
		}
	}
}

type key int

const (
	keyNone key = iota
	keyUp
	keyDown
	keyPrev
	keyNext
	keyEnter
	keyQuit
)

// parseKey understands the ANSI sequences terminals send (Windows Terminal too,
// since raw mode enables virtual-terminal input).
func parseKey(b []byte) key {
	switch string(b) {
	case "\x1b[A", "\x1bOA", "k":
		return keyUp
	case "\x1b[B", "\x1bOB", "j":
		return keyDown
	case "\x1b[D", "\x1b[5~":
		return keyPrev
	case "\x1b[C", "\x1b[6~":
		return keyNext
	case "\r", "\n":
		return keyEnter
	case "q", "\x1b", "\x03":
		return keyQuit
	}
	return keyNone
}

// drawPage prints the page holding cur and returns how many lines it used, so
// the next call can overwrite them. Raw mode needs explicit \r\n.
func drawPage(out io.Writer, width int, title string, items []string, cur, pageSize, prev int) int {
	clearLines(out, prev)
	start := cur / pageSize * pageSize
	end := min(start+pageSize, len(items))
	pages := (len(items) + pageSize - 1) / pageSize
	lines := 0
	fmt.Fprintf(out, "%s\r\n", fit(fmt.Sprintf("%s  (página %d/%d)", title, start/pageSize+1, pages), width))
	lines++
	for i := start; i < end; i++ {
		mark := "  "
		if i == cur {
			mark = "> "
		}
		fmt.Fprintf(out, "%s\r\n", fit(mark+items[i], width))
		lines++
	}
	fmt.Fprintf(out, "%s\r\n", fit("↑↓ mover · ←→ página · Enter elegir · q salir", width))
	return lines + 1
}

// fit cuts s so it fits on one terminal row: a wrapped line would take two rows
// and clearLines would leave the first one behind.
// shortcut: counts runes, not cell width; wide characters (CJK, emoji) can still wrap.
func fit(s string, width int) string {
	r := []rune(s)
	if width < 2 || len(r) < width {
		return s
	}
	return string(r[:width-2]) + "…"
}

// clearLines moves up n lines and erases from there down.
func clearLines(out io.Writer, n int) {
	if n > 0 {
		fmt.Fprintf(out, "\x1b[%dA\r\x1b[J", n)
	}
}
