package tagging

import (
	"reflect"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
)

func set(entries ...*bitpkg.Entry) *bitpkg.EntrySet {
	s := &bitpkg.EntrySet{ByID: map[string]*bitpkg.Entry{}, Paths: map[string]string{}}
	for _, e := range entries {
		s.ByID[e.ID] = e
	}
	return s
}

func TestVocabularyAndPending(t *testing.T) {
	s := set(
		&bitpkg.Entry{ID: "a", Status: bitpkg.StatusActive, Tags: []string{"UI", "react"}},
		&bitpkg.Entry{ID: "b", Status: bitpkg.StatusActive, Tags: []string{"ui"}},
		&bitpkg.Entry{ID: "c", Status: bitpkg.StatusActive},
		&bitpkg.Entry{ID: "d", Status: bitpkg.StatusSuperseded, Tags: []string{"viejo"}},
	)
	want := []VocabTag{{"ui", 2}, {"react", 1}}
	if got := Vocabulary(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("vocabulario = %+v, quería %+v", got, want)
	}
	if got := Pending(s, false); len(got) != 1 || got[0].ID != "c" {
		t.Fatalf("pendientes sin --all: %+v", got)
	}
	if got := Pending(s, true); len(got) != 3 {
		t.Fatalf("pendientes con --all: %d, quería 3 (las vigentes)", len(got))
	}
}

func TestSanitize(t *testing.T) {
	entries := []*bitpkg.Entry{{ID: "a", Tags: []string{"ui"}}, {ID: "b"}}
	got := Sanitize(entries, []Suggestion{
		{Entry: "a", Tags: []string{"UI", "Base de Datos", "ui"}}, // ui ya lo tiene
		{Entry: "zzz", Tags: []string{"x"}},                       // entrada desconocida
		{Entry: "b", Tags: []string{"a", "b", "c", "d", "e", ""}}, // tope de 4, vacío fuera
	})
	want := []Suggestion{{"a", []string{"base-de-datos"}}, {"b", []string{"a", "b", "c", "d"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Sanitize = %+v, quería %+v", got, want)
	}
}
