package bitpkg

import (
	"crypto/rand"
	"time"
)

// SectionPrefix returns the ID prefix of a section: the known one (bus, tech,
// arch, conv) or one derived from its name.
func SectionPrefix(section string) string {
	if info, ok := knownSections[section]; ok {
		return info.Prefix
	}
	return sectionPrefix(section)
}

// NewID returns a fresh entry ID for section: its prefix, "-" and a ULID
// (time-ordered, with 80 random bits so simultaneous contributors do not
// collide).
func NewID(section string, now time.Time) (string, error) {
	u, err := newULID(now)
	if err != nil {
		return "", err
	}
	return SectionPrefix(section) + "-" + u, nil
}

// crockford is the Crockford base32 alphabet used by ULIDs.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newULID encodes 48 bits of milliseconds and 80 random bits as 26
// Crockford base32 characters.
func newULID(now time.Time) (string, error) {
	var b [16]byte
	ms := uint64(now.UnixMilli())
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	if _, err := rand.Read(b[6:]); err != nil {
		return "", err
	}
	// 128 bits -> 26 chars of 5 bits; the first char carries the top 3 bits.
	out := make([]byte, 26)
	var acc uint32
	bits := 2 // pad so the 128 bits split evenly into 130
	j := 0
	for _, x := range b {
		acc = acc<<8 | uint32(x)
		bits += 8
		for bits >= 5 {
			bits -= 5
			out[j] = crockford[(acc>>uint(bits))&31]
			j++
		}
	}
	return string(out), nil
}
