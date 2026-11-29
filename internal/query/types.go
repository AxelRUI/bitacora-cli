// Package query serves a context package to consumers (agents, CI, bots):
// sessions pinned to a version, a small index, reads and search, filtered by
// the consumer's layers and recorded in the audit log.
//
// It is the source of truth behind both the HTTP API and the MCP server,
// which are thin adapters over Backend.
package query

import (
	"context"
	"errors"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
)

var (
	// ErrNotFound means the session, section or entry does not exist or is
	// not visible to the consumer. Both cases look the same on purpose, so a
	// consumer cannot probe for entries in layers it cannot read.
	ErrNotFound = errors.New("no encontrado")
	// ErrNoVersion means no published version matches the requested range.
	ErrNoVersion = errors.New("ninguna versión publicada coincide con el rango")
	// ErrBadRequest means the request is malformed (e.g. an invalid range).
	ErrBadRequest = errors.New("petición inválida")
)

// UnpublishedVersion is the version reported when a session is pinned to the
// tip of main because the package has no published versions yet.
const UnpublishedVersion = "sin publicar"

// Backend is the consumption contract (handoff §8). The local Service and the
// HTTP API client both implement it, so the MCP server works the same with
// either.
type Backend interface {
	// CreateSession resolves the version range, pins the version and returns
	// the session with its index. An empty range means "latest".
	CreateSession(ctx context.Context, versionRange string) (*SessionInfo, error)
	Index(ctx context.Context, sessionID string) (*Index, error)
	Section(ctx context.Context, sessionID, section string) (*SectionContent, error)
	Entry(ctx context.Context, sessionID, id string) (*EntryContent, error)
	Search(ctx context.Context, sessionID string, req SearchRequest) (*SearchResults, error)
}

// SessionInfo is returned when a session is created.
type SessionInfo struct {
	SessionID string `json:"session_id"`
	Package   string `json:"package"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Index     *Index `json:"index"`
}

// Index is the small summary an agent gets at the start of a session:
// pinned version, rules that always apply and what exists to ask for.
type Index struct {
	SessionID string         `json:"session_id"`
	Package   string         `json:"package"`
	Version   string         `json:"version"`
	Commit    string         `json:"commit"`
	Critical  []IndexEntry   `json:"critical"`
	Sections  []IndexSection `json:"sections"`
}

// IndexSection lists the active entries of a section.
type IndexSection struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Entries     []IndexEntry `json:"entries"`
}

// IndexEntry is an entry as listed in the index: enough to decide whether to
// read it.
type IndexEntry struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Tags  []string `json:"tags,omitempty"`
}

// SectionContent is the full content of a section's active entries.
type SectionContent struct {
	SessionID   string          `json:"session_id"`
	Version     string          `json:"version"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Entries     []*bitpkg.Entry `json:"entries"`
}

// EntryContent is one entry with its replacement chain.
type EntryContent struct {
	SessionID string        `json:"session_id"`
	Version   string        `json:"version"`
	Entry     *bitpkg.Entry `json:"entry"`
	// SupersededBy lists visible entries that replace this one.
	SupersededBy []string `json:"superseded_by,omitempty"`
}

// SearchRequest is a search query.
type SearchRequest struct {
	Query string `json:"query"`
	// Section restricts the search to one section (optional).
	Section string `json:"section,omitempty"`
	// IncludeInactive also searches superseded and obsolete entries.
	IncludeInactive bool `json:"include_inactive,omitempty"`
	// Limit caps the number of hits (default DefaultSearchLimit).
	Limit int `json:"limit,omitempty"`
}

// Search limits.
const (
	DefaultSearchLimit = 8
	MaxSearchLimit     = 50
)

// SearchResults are the hits of a search, best first.
type SearchResults struct {
	SessionID string      `json:"session_id"`
	Version   string      `json:"version"`
	Query     string      `json:"query"`
	Hits      []SearchHit `json:"hits"`
}

// SearchHit is a matching entry with a relevant fragment.
type SearchHit struct {
	ID      string  `json:"id"`
	Section string  `json:"section"`
	Status  string  `json:"status"`
	Title   string  `json:"title"`
	Snippet string  `json:"snippet"`
	Score   float64 `json:"score"`
}
