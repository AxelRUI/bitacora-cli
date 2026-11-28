package version

import (
	"errors"
	"testing"
)

var tags = []string{"v0.1.0", "v0.1.4", "v0.2.0", "v1.0.0", "v1.2.0", "v1.2.7", "v1.3.1", "v2.0.0", "release-x", "v1.4"}

func TestHighest(t *testing.T) {
	cases := map[string]string{
		"":       "v2.0.0",
		"latest": "v2.0.0",
		"1.2.0":  "v1.2.0",
		"v1.2.0": "v1.2.0",
		"^1.2":   "v1.3.1",
		"^1":     "v1.3.1",
		"^0.1":   "v0.1.4",
		"^0.1.2": "v0.1.4",
		"~1.2":   "v1.2.7",
		"~1":     "v1.3.1",
		"1":      "v1.3.1",
		"1.x":    "v1.3.1",
		"1.2.x":  "v1.2.7",
		"1.2.*":  "v1.2.7",
		"0":      "v0.2.0",
	}
	for in, want := range cases {
		r, err := ParseRange(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		_, tag, ok := Highest(r, tags)
		if !ok || tag != want {
			t.Errorf("%q: got %q (ok=%v), want %q", in, tag, ok, want)
		}
	}
}

func TestNoMatch(t *testing.T) {
	r, _ := ParseRange("^3")
	if _, _, ok := Highest(r, tags); ok {
		t.Fatal("^3 should not match")
	}
	r, _ = ParseRange("latest")
	if _, _, ok := Highest(r, nil); ok {
		t.Fatal("no tags should not match")
	}
}

func TestBadRanges(t *testing.T) {
	for _, in := range []string{"^1.x", ">=1", "1.2.3.4", "01.2", "abc", "v", "^"} {
		if _, err := ParseRange(in); !errors.Is(err, ErrBadRange) {
			t.Errorf("%q: want ErrBadRange, got %v", in, err)
		}
	}
}
