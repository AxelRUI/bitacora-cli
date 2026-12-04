package cli

import (
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
)

func TestParseKey(t *testing.T) {
	cases := map[string]key{
		"\x1b[A": keyUp, "\x1b[B": keyDown, "\x1b[D": keyPrev, "\x1b[C": keyNext,
		"\r": keyEnter, "q": keyQuit, "\x1b": keyQuit, "x": keyNone,
	}
	for in, want := range cases {
		if got := parseKey([]byte(in)); got != want {
			t.Errorf("parseKey(%q) = %v, quería %v", in, got, want)
		}
	}
}

func TestFindListed(t *testing.T) {
	list := []listedEntry{
		{Entry: &bitpkg.Entry{ID: "conv-01AAA"}},
		{Entry: &bitpkg.Entry{ID: "conv-01AAB"}},
		{Entry: &bitpkg.Entry{ID: "conv-02ZZZ"}},
	}
	if e, err := findListed(list, "conv-01AAA"); err != nil || e.ID != "conv-01AAA" {
		t.Fatalf("id exacto: %v %v", e, err)
	}
	if e, err := findListed(list, "conv-02"); err != nil || e.ID != "conv-02ZZZ" {
		t.Fatalf("prefijo único: %v %v", e, err)
	}
	if _, err := findListed(list, "conv-01"); err == nil {
		t.Fatal("un prefijo ambiguo debe fallar")
	}
	if _, err := findListed(list, "nada"); err == nil {
		t.Fatal("un id inexistente debe fallar")
	}
}

func TestFit(t *testing.T) {
	if got := fit("abcdef", 10); got != "abcdef" {
		t.Errorf("corto: %q", got)
	}
	if got := fit("abcdefghij", 6); got != "abcd…" {
		t.Errorf("largo: %q", got)
	}
}
