package userconfig

import (
	"path/filepath"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	t.Setenv(PathEnv, filepath.Join(t.TempDir(), "sub", "config.json"))

	c, err := Load()
	if err != nil || c.Tags.Model != "" {
		t.Fatalf("sin archivo debe dar config vacía: %+v %v", c, err)
	}
	if err := c.Set("tags.model", []string{"haiku"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("tags.command", []string{"pwsh", "-File", "C:/a b/x.ps1"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("tags.model"); got != "haiku" {
		t.Fatalf("tags.model = %q", got)
	}
	if len(c.Tags.Command) != 3 || c.Tags.Command[2] != "C:/a b/x.ps1" {
		t.Fatalf("el argv debe conservar los espacios: %q", c.Tags.Command)
	}
	if err := c.Unset("tags.model"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("tags.model"); got != "" {
		t.Fatalf("unset no limpió: %q", got)
	}
}

func TestErrors(t *testing.T) {
	var c Config
	if _, err := c.Get("x"); err == nil {
		t.Error("clave desconocida debe fallar")
	}
	if c.Set("tags.model", nil) == nil || c.Set("tags.model", []string{"a", "b"}) == nil || c.Set("x", []string{"a"}) == nil {
		t.Error("set inválido debe fallar")
	}
	if c.Unset("x") == nil {
		t.Error("unset de clave desconocida debe fallar")
	}
}
