package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const proposalSchema = `
CREATE TABLE IF NOT EXISTS proposals (
	number        INTEGER PRIMARY KEY,
	message       TEXT NOT NULL,
	author        TEXT NOT NULL,
	branch        TEXT NOT NULL,
	base_commit   TEXT NOT NULL,
	base_version  TEXT NOT NULL,
	head_commit   TEXT NOT NULL,
	sections      TEXT NOT NULL,
	status        TEXT NOT NULL,
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL,
	approved_by   TEXT,
	approved_at   INTEGER,
	merge_commit  TEXT,
	version       TEXT
);
CREATE TABLE IF NOT EXISTS proposal_events (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	at        INTEGER NOT NULL,
	proposal  INTEGER NOT NULL REFERENCES proposals(number),
	actor     TEXT NOT NULL,
	action    TEXT NOT NULL,
	detail    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS proposal_events_by_proposal ON proposal_events(proposal, id);
`

// Proposal statuses.
const (
	ProposalOpen     = "abierta"
	ProposalApproved = "aprobada"
)

// Proposal actions recorded in the proposal audit log.
const (
	ActionPropose = "propose"
	ActionUpdate  = "update"
	ActionApprove = "approve"
	ActionSync    = "sync"
	ActionResolve = "resolve"
)

// ProposalPrefix starts every proposal ID (prop-1, prop-2...).
const ProposalPrefix = "prop-"

// Proposal is a set of context changes pending review, kept in a branch of
// the package repo.
type Proposal struct {
	Number  int    `json:"number"`
	Message string `json:"message"`
	// Author is the git user.email of who proposed it.
	Author string `json:"author"`
	Branch string `json:"branch"`
	// BaseCommit / BaseVersion are where the proposal started from.
	BaseCommit  string `json:"base_commit"`
	BaseVersion string `json:"base_version"`
	// HeadCommit is the last commit of the proposal branch.
	HeadCommit string `json:"head_commit"`
	// Sections are the sections it touches ("" for files outside sections).
	Sections   []string   `json:"sections"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ApprovedBy string     `json:"approved_by,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	// MergeCommit and Version are set once approved and published.
	MergeCommit string `json:"merge_commit,omitempty"`
	Version     string `json:"version,omitempty"`
}

// ID returns the user-facing ID (prop-N).
func (p *Proposal) ID() string { return ProposalPrefix + strconv.Itoa(p.Number) }

// ParseProposalID accepts "prop-N" or "N".
func ParseProposalID(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(s), ProposalPrefix))
	if err != nil || n < 1 {
		return 0, fmt.Errorf("propuesta %q inválida (ej. %s1)", s, ProposalPrefix)
	}
	return n, nil
}

// ProposalEvent is one entry of a proposal's audit log.
type ProposalEvent struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Proposal int       `json:"proposal"`
	Actor    string    `json:"actor"`
	Action   string    `json:"action"`
	Detail   string    `json:"detail"`
}

// NextProposalNumber returns the number the next proposal will get.
func (s *Store) NextProposalNumber() (int, error) {
	var n sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(number) FROM proposals`).Scan(&n); err != nil {
		return 0, err
	}
	return int(n.Int64) + 1, nil
}

// CreateProposal stores a new open proposal with p.Number and records the
// event, atomically.
func (s *Store) CreateProposal(p *Proposal, detail string) error {
	now := s.now().UTC().Truncate(time.Second)
	p.Status, p.CreatedAt, p.UpdatedAt = ProposalOpen, now, now
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO proposals (number, message, author, branch, base_commit, base_version, head_commit, sections, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Number, p.Message, p.Author, p.Branch, p.BaseCommit, p.BaseVersion, p.HeadCommit, encodeList(p.Sections), p.Status, now.Unix(), now.Unix())
	if err != nil {
		return err
	}
	if err := addEvent(tx, now, p.Number, p.Author, ActionPropose, detail); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateProposal records new commits on an open proposal.
func (s *Store) UpdateProposal(p *Proposal, actor, detail string) error {
	now := s.now().UTC().Truncate(time.Second)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE proposals SET head_commit = ?, sections = ?, updated_at = ? WHERE number = ? AND status = ?`,
		p.HeadCommit, encodeList(p.Sections), now.Unix(), p.Number, ProposalOpen)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("propuesta %s: no está abierta", p.ID())
	}
	if err := addEvent(tx, now, p.Number, actor, ActionUpdate, detail); err != nil {
		return err
	}
	p.UpdatedAt = now
	return tx.Commit()
}

// RebaseProposal records that an open proposal was brought up to date with a
// newer base (action ActionSync or ActionResolve): new base commit/version,
// head and sections.
func (s *Store) RebaseProposal(p *Proposal, actor, action, detail string) error {
	now := s.now().UTC().Truncate(time.Second)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE proposals SET base_commit = ?, base_version = ?, head_commit = ?, sections = ?, updated_at = ? WHERE number = ? AND status = ?`,
		p.BaseCommit, p.BaseVersion, p.HeadCommit, encodeList(p.Sections), now.Unix(), p.Number, ProposalOpen)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("propuesta %s: no está abierta", p.ID())
	}
	if err := addEvent(tx, now, p.Number, actor, action, detail); err != nil {
		return err
	}
	p.UpdatedAt = now
	return tx.Commit()
}

// ApproveProposal marks an open proposal as approved and published.
func (s *Store) ApproveProposal(p *Proposal, approver, mergeCommit, version, detail string) error {
	now := s.now().UTC().Truncate(time.Second)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE proposals SET status = ?, head_commit = ?, approved_by = ?, approved_at = ?, merge_commit = ?, version = ?, updated_at = ?
		WHERE number = ? AND status = ?`,
		ProposalApproved, p.HeadCommit, approver, now.Unix(), mergeCommit, version, now.Unix(), p.Number, ProposalOpen)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("propuesta %s: no está abierta", p.ID())
	}
	if err := addEvent(tx, now, p.Number, approver, ActionApprove, detail); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	p.Status, p.ApprovedBy, p.ApprovedAt, p.MergeCommit, p.Version, p.UpdatedAt = ProposalApproved, approver, &now, mergeCommit, version, now
	return nil
}

func addEvent(tx *sql.Tx, at time.Time, number int, actor, action, detail string) error {
	_, err := tx.Exec(`INSERT INTO proposal_events (at, proposal, actor, action, detail) VALUES (?, ?, ?, ?, ?)`,
		at.Unix(), number, actor, action, detail)
	return err
}

const proposalCols = `number, message, author, branch, base_commit, base_version, head_commit, sections, status, created_at, updated_at, approved_by, approved_at, merge_commit, version`

func scanProposal(r scanner) (*Proposal, error) {
	var (
		p                          Proposal
		sections                   string
		created, updated           int64
		approvedBy, merge, version sql.NullString
		approvedAt                 sql.NullInt64
	)
	err := r.Scan(&p.Number, &p.Message, &p.Author, &p.Branch, &p.BaseCommit, &p.BaseVersion, &p.HeadCommit,
		&sections, &p.Status, &created, &updated, &approvedBy, &approvedAt, &merge, &version)
	if err != nil {
		return nil, err
	}
	p.Sections = decodeList(sections)
	p.CreatedAt = time.Unix(created, 0).UTC()
	p.UpdatedAt = time.Unix(updated, 0).UTC()
	p.ApprovedBy, p.MergeCommit, p.Version = approvedBy.String, merge.String, version.String
	p.ApprovedAt = nullTime(approvedAt)
	return &p, nil
}

// GetProposal returns a proposal by number, or ErrNotFound.
func (s *Store) GetProposal(number int) (*Proposal, error) {
	p, err := scanProposal(s.db.QueryRow(`SELECT `+proposalCols+` FROM proposals WHERE number = ?`, number))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("propuesta %s%d: %w", ProposalPrefix, number, ErrNotFound)
	}
	return p, err
}

// ProposalByBranch returns the open proposal kept in branch, or ErrNotFound.
func (s *Store) ProposalByBranch(branch string) (*Proposal, error) {
	p, err := scanProposal(s.db.QueryRow(`SELECT `+proposalCols+` FROM proposals WHERE branch = ? AND status = ?`, branch, ProposalOpen))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("propuesta en %s: %w", branch, ErrNotFound)
	}
	return p, err
}

// ListProposals returns the proposals with the given status (all if empty),
// oldest first.
func (s *Store) ListProposals(status string) ([]*Proposal, error) {
	q := `SELECT ` + proposalCols + ` FROM proposals`
	var args []any
	if status != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	rows, err := s.db.Query(q+` ORDER BY number`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Proposal
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProposalEvents returns a proposal's audit log in order.
func (s *Store) ProposalEvents(number int) ([]ProposalEvent, error) {
	rows, err := s.db.Query(`SELECT id, at, proposal, actor, action, detail FROM proposal_events WHERE proposal = ? ORDER BY id`, number)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProposalEvent
	for rows.Next() {
		var (
			ev ProposalEvent
			at int64
		)
		if err := rows.Scan(&ev.ID, &at, &ev.Proposal, &ev.Actor, &ev.Action, &ev.Detail); err != nil {
			return nil, err
		}
		ev.At = time.Unix(at, 0).UTC()
		out = append(out, ev)
	}
	return out, rows.Err()
}
