package tagging

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/userconfig"
)

// TestHelperProcess is not a test: Command tests re-run the test binary as the
// external tagger.
func TestHelperProcess(t *testing.T) {
	switch os.Getenv("BITA_TAGS_HELPER") {
	case "ok":
		var in struct {
			Task    string `json:"task"`
			Entries []struct {
				ID string `json:"id"`
			} `json:"entries"`
		}
		if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil || in.Task != "tags" {
			fmt.Fprintln(os.Stderr, "payload inesperado")
			os.Exit(2)
		}
		fmt.Printf(`{"suggestions":[{"entry":%q,"tags":["ui"]}]}`, in.Entries[0].ID)
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "sin credenciales")
		os.Exit(3)
	}
}

func helper() *Command {
	return &Command{Argv: []string{os.Args[0], "-test.run=TestHelperProcess"}}
}

func TestCommandSuggest(t *testing.T) {
	entries := []*bitpkg.Entry{{ID: "a", Title: "t", Body: "b"}}

	t.Setenv("BITA_TAGS_HELPER", "ok")
	got, err := helper().Suggest(context.Background(), entries, nil)
	if err != nil || len(got) != 1 || got[0].Entry != "a" || got[0].Tags[0] != "ui" {
		t.Fatalf("got = %+v err = %v", got, err)
	}

	t.Setenv("BITA_TAGS_HELPER", "fail")
	if _, err := helper().Suggest(context.Background(), entries, nil); err == nil || !strings.Contains(err.Error(), "sin credenciales") {
		t.Fatalf("el error debe incluir stderr del comando: %v", err)
	}

	if _, err := (&Command{Argv: []string{"no-existe-xyz"}}).Suggest(context.Background(), entries, nil); err == nil {
		t.Fatal("un comando inexistente debe fallar")
	}
}

func TestFromSettings(t *testing.T) {
	cases := []struct {
		name string
		r    *bitpkg.ReviewSettings
		want string // "claude", "command" or "" (unavailable)
	}{
		{"por defecto usa la API", nil, "claude"},
		{"tagsCommand gana", &bitpkg.ReviewSettings{TagsCommand: []string{"pwsh"}}, "command"},
		{"tagsCommand gana al provider claude", &bitpkg.ReviewSettings{Provider: bitpkg.ReviewClaude, TagsCommand: []string{"x"}}, "command"},
		{"none lo desactiva", &bitpkg.ReviewSettings{Provider: bitpkg.ReviewNone, TagsCommand: []string{"x"}}, ""},
		{"command sin tagsCommand no mezcla protocolos", &bitpkg.ReviewSettings{Provider: bitpkg.ReviewCommand, Command: []string{"x"}}, ""},
	}
	for _, c := range cases {
		got, _ := FromSettings(c.r)
		kind := ""
		switch got.(type) {
		case *Claude:
			kind = "claude"
		case *Command:
			kind = "command"
		}
		if kind != c.want {
			t.Errorf("%s: %q, quería %q", c.name, kind, c.want)
		}
	}
}

func TestFromUser(t *testing.T) {
	t.Setenv("BITA_TAGS_MODEL", "")
	u := &userconfig.Config{}
	u.Tags.Command = []string{"mi-script"}
	u.Tags.Model = "haiku"
	got, _ := FromUser(&bitpkg.ReviewSettings{TagsCommand: []string{"del-equipo"}, Model: "opus"}, u)
	c, ok := got.(*Command)
	if !ok || c.Argv[0] != "mi-script" || c.Model != "haiku" {
		t.Fatalf("la config personal debe ganar: %+v", got)
	}

	// Sin tags.model, el review.model del proyecto no se pasa a un comando.
	u.Tags.Model = ""
	got, _ = FromUser(&bitpkg.ReviewSettings{Model: "opus"}, u)
	if got.(*Command).Model != "" {
		t.Fatal("review.model no debe llegar al comando")
	}

	// La variable de entorno gana a la config.
	t.Setenv("BITA_TAGS_MODEL", "sonnet")
	u.Tags.Model = "haiku"
	got, _ = FromUser(nil, u)
	if got.(*Command).Model != "sonnet" {
		t.Fatalf("el entorno debe ganar: %q", got.(*Command).Model)
	}

	// Con la API, tags.model es el modelo.
	t.Setenv("BITA_TAGS_MODEL", "")
	got, _ = FromUser(nil, &userconfig.Config{Tags: struct {
		Model   string   `json:"model,omitempty"`
		Command []string `json:"command,omitempty"`
	}{Model: "haiku"}})
	if got.Name() != "haiku" {
		t.Fatalf("modelo API = %q", got.Name())
	}
}
