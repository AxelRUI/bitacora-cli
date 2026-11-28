package cli

import (
	"bytes"
	"strings"
	"testing"
)

func execute(args ...string) (string, error) {
	root := NewRootCmd()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(args)
	err := root.Execute()
	return buf.String(), err
}

func TestCommandsReturnPlaceholder(t *testing.T) {
	cases := [][]string{
		{"clone", "pagos"},
		{"sync"},
		{"new", "arquitectura"},
		{"supersede", "tec-01", "--by", "arch-01"},
		{"status"},
		{"diff"},
		{"check"},
		{"propose", "-m", "mensaje"},
		{"resolve"},
		{"review"},
		{"review", "prop-1"},
		{"approve", "prop-1"},
		{"history", "arch-01"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out, err := execute(args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			want := "bita " + args[0] + ": no implementado todavía"
			if !strings.Contains(out, want) {
				t.Fatalf("output %q does not contain %q", out, want)
			}
		})
	}
}

func TestCommandsRejectInvalidArgs(t *testing.T) {
	cases := [][]string{
		{"new"},
		{"clone"},
		{"history"},
		{"supersede", "tec-01"},
		{"propose"},
		{"status", "extra"},
		{"init", "a", "b"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if _, err := execute(args...); err == nil {
				t.Fatalf("want error for %v", args)
			}
		})
	}
}
