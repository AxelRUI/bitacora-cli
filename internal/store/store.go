// Package store keeps Bitácora's local metadata in SQLite: consumer tokens,
// query sessions, proposals and the audit logs.
//
// It never stores context: entries live in the package's git repository.
// Tokens are stored only as a SHA-256 hash; the secret is shown once at
// creation time.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go driver, registers "sqlite"
)

// FileName is the database file inside the package's state folder.
const FileName = "bita.db"

var (
	// ErrNotFound means the requested token, session or proposal does not exist.
	ErrNotFound = errors.New("no existe")
	// ErrUnauthorized means the credential is missing, unknown, expired or revoked.
	ErrUnauthorized = errors.New("credencial inválida, expirada o revocada")
)

// Roles a token can have (handoff §9). Only consumption is implemented today;
// the role is stored so later commands can enforce it.
const (
	RoleConsumer    = "consumidor"
	RoleContributor = "contribuidor"
	RoleOwner       = "responsable"
	RoleAdmin       = "admin"
)

// Roles lists the valid roles, from least to most privileged.
var Roles = []string{RoleConsumer, RoleContributor, RoleOwner, RoleAdmin}

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool {
	for _, x := range Roles {
		if x == r {
			return true
		}
	}
	return false
}

// Store is an open metadata database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens (creating it if needed) the database at path and applies the
// schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("base de metadatos %s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

const schema = `
CREATE TABLE IF NOT EXISTS tokens (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL,
	hash        TEXT NOT NULL,
	role        TEXT NOT NULL,
	layers      TEXT NOT NULL,
	created_at  INTEGER NOT NULL,
	expires_at  INTEGER,
	revoked_at  INTEGER
);
CREATE TABLE IF NOT EXISTS sessions (
	id          TEXT PRIMARY KEY,
	consumer    TEXT NOT NULL,
	package     TEXT NOT NULL,
	range       TEXT NOT NULL,
	version     TEXT NOT NULL,
	commit_sha  TEXT NOT NULL,
	layers      TEXT NOT NULL,
	created_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS audit (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	at          INTEGER NOT NULL,
	session_id  TEXT NOT NULL,
	consumer    TEXT NOT NULL,
	op          TEXT NOT NULL,
	target      TEXT NOT NULL,
	results     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS audit_session ON audit(session_id, id);
`

func (s *Store) migrate() error {
	for _, ddl := range []string{schema, proposalSchema} {
		if _, err := s.db.Exec(ddl); err != nil {
			return err
		}
	}
	return nil
}

// --- tokens -----------------------------------------------------------------

// Token is a consumer credential (without its secret).
type Token struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Role      string     `json:"role"`
	Layers    []string   `json:"layers"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// Active reports whether the token can be used at time t.
func (t *Token) Active(at time.Time) bool {
	return t.RevokedAt == nil && (t.ExpiresAt == nil || at.Before(*t.ExpiresAt))
}

// tokenPrefix makes Bitácora tokens recognizable (e.g. by secret scanners).
const tokenPrefix = "bita_"

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func randomID(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return strings.ToLower(b32.EncodeToString(buf)), nil
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// CreateToken creates a token and returns its secret, which is not stored and
// cannot be recovered. ttl <= 0 means it never expires.
func (s *Store) CreateToken(name, role string, layers []string, ttl time.Duration) (string, *Token, error) {
	if !ValidRole(role) {
		return "", nil, fmt.Errorf("rol %q inválido (usa %s)", role, strings.Join(Roles, ", "))
	}
	if len(layers) == 0 {
		return "", nil, errors.New("el token necesita al menos una capa")
	}
	id, err := randomID(5)
	if err != nil {
		return "", nil, err
	}
	secretPart, err := randomID(32)
	if err != nil {
		return "", nil, err
	}
	secret := tokenPrefix + id + "_" + secretPart
	now := s.now().UTC().Truncate(time.Second)
	t := &Token{ID: id, Name: name, Role: role, Layers: layers, CreatedAt: now}
	var exp any
	if ttl > 0 {
		e := now.Add(ttl)
		t.ExpiresAt = &e
		exp = e.Unix()
	}
	_, err = s.db.Exec(`INSERT INTO tokens (id, name, hash, role, layers, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, name, hashSecret(secret), role, encodeList(layers), now.Unix(), exp)
	if err != nil {
		return "", nil, err
	}
	return secret, t, nil
}

// Authenticate returns the active token whose secret is secret, or
// ErrUnauthorized.
func (s *Store) Authenticate(secret string) (*Token, error) {
	rest, ok := strings.CutPrefix(secret, tokenPrefix)
	if !ok {
		return nil, ErrUnauthorized
	}
	id, _, ok := strings.Cut(rest, "_")
	if !ok || id == "" {
		return nil, ErrUnauthorized
	}
	t, hash, err := s.token(id)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(hashSecret(secret))) != 1 || !t.Active(s.now()) {
		return nil, ErrUnauthorized
	}
	return t, nil
}

func (s *Store) token(id string) (*Token, string, error) {
	row := s.db.QueryRow(`SELECT id, name, hash, role, layers, created_at, expires_at, revoked_at FROM tokens WHERE id = ?`, id)
	t, hash, err := scanToken(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	return t, hash, err
}

type scanner interface{ Scan(dest ...any) error }

func scanToken(r scanner) (*Token, string, error) {
	var (
		t                Token
		hash, layers     string
		created          int64
		expires, revoked sql.NullInt64
	)
	if err := r.Scan(&t.ID, &t.Name, &hash, &t.Role, &layers, &created, &expires, &revoked); err != nil {
		return nil, "", err
	}
	t.Layers = decodeList(layers)
	t.CreatedAt = time.Unix(created, 0).UTC()
	t.ExpiresAt = nullTime(expires)
	t.RevokedAt = nullTime(revoked)
	return &t, hash, nil
}

// ListTokens returns all tokens, oldest first.
func (s *Store) ListTokens() ([]Token, error) {
	rows, err := s.db.Query(`SELECT id, name, hash, role, layers, created_at, expires_at, revoked_at FROM tokens ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		t, _, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// RevokeToken revokes a token by ID. Revoking twice is not an error.
func (s *Store) RevokeToken(id string) error {
	res, err := s.db.Exec(`UPDATE tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?`, s.now().UTC().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("token %q: %w", id, ErrNotFound)
	}
	return nil
}

// --- sessions ---------------------------------------------------------------

// LocalConsumer identifies requests made without a token by the package's
// owner on the same machine (e.g. `bita mcp` over stdio).
const LocalConsumer = "local"

// Session is a consumption period pinned to one package version.
type Session struct {
	ID       string `json:"id"`
	Consumer string `json:"consumer"`
	Package  string `json:"package"`
	// Range is the version range requested by the consumer.
	Range string `json:"range"`
	// Version is the resolved version (e.g. "1.2.0", or "sin publicar").
	Version string `json:"version"`
	// Commit is the package repo commit every query of the session reads.
	Commit string `json:"commit"`
	// Layers are the layers the consumer could read when the session started.
	Layers    []string  `json:"layers"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateSession stores a new session, assigning its ID and creation time.
func (s *Store) CreateSession(sess *Session) error {
	id, err := randomID(10)
	if err != nil {
		return err
	}
	sess.ID = "ses_" + id
	sess.CreatedAt = s.now().UTC().Truncate(time.Second)
	_, err = s.db.Exec(`INSERT INTO sessions (id, consumer, package, range, version, commit_sha, layers, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.Consumer, sess.Package, sess.Range, sess.Version, sess.Commit, encodeList(sess.Layers), sess.CreatedAt.Unix())
	return err
}

// GetSession returns a session by ID, or ErrNotFound.
func (s *Store) GetSession(id string) (*Session, error) {
	var (
		sess    Session
		layers  string
		created int64
	)
	err := s.db.QueryRow(`SELECT id, consumer, package, range, version, commit_sha, layers, created_at FROM sessions WHERE id = ?`, id).
		Scan(&sess.ID, &sess.Consumer, &sess.Package, &sess.Range, &sess.Version, &sess.Commit, &layers, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("sesión %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	sess.Layers = decodeList(layers)
	sess.CreatedAt = time.Unix(created, 0).UTC()
	return &sess, nil
}

// --- audit ------------------------------------------------------------------

// AuditEvent is one recorded query.
type AuditEvent struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	SessionID string    `json:"session_id"`
	Consumer  string    `json:"consumer"`
	// Op is the operation: session, index, section, entry or search.
	Op string `json:"op"`
	// Target is what was asked for: a section, an entry ID or a search query.
	Target string `json:"target"`
	// Results are the entry IDs returned to the consumer.
	Results []string `json:"results"`
}

// RecordAudit appends an event to the audit log.
func (s *Store) RecordAudit(ev AuditEvent) error {
	_, err := s.db.Exec(`INSERT INTO audit (at, session_id, consumer, op, target, results) VALUES (?, ?, ?, ?, ?, ?)`,
		s.now().UTC().UnixMilli(), ev.SessionID, ev.Consumer, ev.Op, ev.Target, encodeList(ev.Results))
	return err
}

// SessionAudit returns the events of a session in the order they happened.
func (s *Store) SessionAudit(sessionID string) ([]AuditEvent, error) {
	rows, err := s.db.Query(`SELECT id, at, session_id, consumer, op, target, results FROM audit WHERE session_id = ? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEvent
	for rows.Next() {
		var (
			ev      AuditEvent
			at      int64
			results string
		)
		if err := rows.Scan(&ev.ID, &at, &ev.SessionID, &ev.Consumer, &ev.Op, &ev.Target, &results); err != nil {
			return nil, err
		}
		ev.At = time.UnixMilli(at).UTC()
		ev.Results = decodeList(results)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// --- helpers ----------------------------------------------------------------

func encodeList(l []string) string {
	if l == nil {
		l = []string{}
	}
	data, _ := json.Marshal(l)
	return string(data)
}

func decodeList(s string) []string {
	var l []string
	_ = json.Unmarshal([]byte(s), &l)
	return l
}

func nullTime(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := time.Unix(n.Int64, 0).UTC()
	return &t
}
