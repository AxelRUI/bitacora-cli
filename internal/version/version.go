// Package version parses package versions (git tags vX.Y.Z) and resolves
// version ranges against them.
//
// Supported ranges: "" or "latest" (highest), exact "1.2.3" / "v1.2.3",
// caret "^1.2.3" / "^1.2" / "^1" (same major; same minor while major is 0),
// tilde "~1.2.3" / "~1.2" (same minor), and wildcards "1", "1.x", "1.2.x",
// "1.2.*". Pre-release tags are not supported and are ignored.
package version

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Version is a released package version.
type Version struct {
	Major, Minor, Patch int
}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Tag returns the git tag name of the version (vX.Y.Z).
func (v Version) Tag() string { return "v" + v.String() }

// Less reports whether v sorts before w.
func (v Version) Less(w Version) bool {
	if v.Major != w.Major {
		return v.Major < w.Major
	}
	if v.Minor != w.Minor {
		return v.Minor < w.Minor
	}
	return v.Patch < w.Patch
}

// ParseTag parses a tag of the form vX.Y.Z (the "v" is optional).
func ParseTag(tag string) (Version, bool) {
	parts, ok := splitNums(strings.TrimPrefix(tag, "v"))
	if !ok || len(parts) != 3 {
		return Version{}, false
	}
	return Version{parts[0], parts[1], parts[2]}, true
}

func splitNums(s string) ([]int, bool) {
	if s == "" {
		return nil, false
	}
	var out []int
	for _, p := range strings.Split(s, ".") {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return nil, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// ErrBadRange means the range string has an unsupported syntax.
var ErrBadRange = errors.New("rango de versión inválido")

// Range selects versions.
type Range struct {
	raw   string
	match func(Version) bool
}

func (r Range) String() string { return r.raw }

// Matches reports whether v is in the range.
func (r Range) Matches(v Version) bool { return r.match(v) }

// ParseRange parses a version range. See the package doc for the syntax.
func ParseRange(s string) (Range, error) {
	raw := strings.TrimSpace(s)
	if raw == "" || raw == "latest" {
		return Range{raw: "latest", match: func(Version) bool { return true }}, nil
	}
	bad := fmt.Errorf("%w: %q (usa latest, 1.2.3, ^1.2, ~1.2 o 1.x)", ErrBadRange, s)
	op := ""
	body := raw
	if raw[0] == '^' || raw[0] == '~' {
		op, body = raw[:1], raw[1:]
	}
	body = strings.TrimPrefix(body, "v")
	// Wildcards are only allowed without an operator: "1.x", "1.2.*".
	segs := strings.Split(body, ".")
	for len(segs) > 1 && (segs[len(segs)-1] == "x" || segs[len(segs)-1] == "*") {
		if op != "" {
			return Range{}, bad
		}
		segs = segs[:len(segs)-1]
	}
	nums, ok := splitNums(strings.Join(segs, "."))
	if !ok || len(nums) > 3 {
		return Range{}, bad
	}
	for len(nums) < 3 {
		nums = append(nums, -1) // -1 = unspecified
	}
	base := Version{nums[0], max(nums[1], 0), max(nums[2], 0)}
	atLeast := func(v Version) bool { return !v.Less(base) }

	var match func(Version) bool
	switch op {
	case "^":
		match = func(v Version) bool {
			if !atLeast(v) || v.Major != base.Major {
				return false
			}
			// Below 1.0.0 the minor is the breaking component.
			if base.Major == 0 && nums[1] >= 0 {
				return v.Minor == base.Minor
			}
			return true
		}
	case "~":
		match = func(v Version) bool {
			if !atLeast(v) || v.Major != base.Major {
				return false
			}
			return nums[1] < 0 || v.Minor == base.Minor
		}
	default:
		match = func(v Version) bool {
			return v.Major == nums[0] &&
				(nums[1] < 0 || v.Minor == nums[1]) &&
				(nums[2] < 0 || v.Patch == nums[2])
		}
	}
	return Range{raw: raw, match: match}, nil
}

// Highest returns the highest version among tags that matches r, and its tag.
// Tags that are not vX.Y.Z are ignored.
func Highest(r Range, tags []string) (Version, string, bool) {
	type cand struct {
		v   Version
		tag string
	}
	var cs []cand
	for _, t := range tags {
		if v, ok := ParseTag(t); ok && r.Matches(v) {
			cs = append(cs, cand{v, t})
		}
	}
	if len(cs) == 0 {
		return Version{}, "", false
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].v.Less(cs[j].v) })
	best := cs[len(cs)-1]
	return best.v, best.tag, true
}

// Bump is the size of a version increment (handoff §7): major when a rule is
// replaced, made obsolete or removed; minor for new entries; patch for edits.
type Bump int

// Bump levels, from smallest to largest.
const (
	NoBump Bump = iota
	Patch
	Minor
	Major
)

func (b Bump) String() string {
	switch b {
	case Patch:
		return "parche"
	case Minor:
		return "menor"
	case Major:
		return "mayor"
	}
	return "ninguno"
}

// First is the version published when a package has none yet.
var First = Version{1, 0, 0}

// Next returns v incremented by b.
func (v Version) Next(b Bump) Version {
	switch b {
	case Major:
		return Version{v.Major + 1, 0, 0}
	case Minor:
		return Version{v.Major, v.Minor + 1, 0}
	case Patch:
		return Version{v.Major, v.Minor, v.Patch + 1}
	}
	return v
}
