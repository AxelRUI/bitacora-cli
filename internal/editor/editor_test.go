package editor

import "testing"

func TestDetectAlwaysHasSystem(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "vim -u NONE")
	c := Detect()
	if last := c[len(c)-1]; last.Argv[0] != System {
		t.Fatalf("el último debe ser el predeterminado del sistema: %+v", last)
	}
	found := false
	for _, e := range c {
		if len(e.Argv) == 3 && e.Argv[0] == "vim" {
			found = true
		}
	}
	if !found {
		t.Fatal("$EDITOR con argumentos debe detectarse como argv")
	}
}

func TestOpenWithoutEditor(t *testing.T) {
	if Open(nil, "x.md") == nil {
		t.Fatal("sin editor debe fallar")
	}
}
