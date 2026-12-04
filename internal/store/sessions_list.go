package store

import "time"

// SessionSummary is a session with the size of its audit trail.
type SessionSummary struct {
	Session
	// Queries is how many queries the session made (including its first index).
	Queries int
	// FullReads is how many distinct entries it received in full (entry or
	// section reads).
	FullReads int
}

// ListSessions returns sessions newest first. consumer filters by consumer ID
// when not empty; a non-zero since drops older sessions; limit caps the result.
//
// shortcut: counts the audit of each session with its own query (N+1); fine for
// a local database and a small limit, join in SQL if listings grow large.
func (s *Store) ListSessions(consumer string, since time.Time, limit int) ([]SessionSummary, error) {
	q := `SELECT id, consumer, package, range, version, commit_sha, layers, created_at FROM sessions WHERE 1=1`
	var args []any
	if consumer != "" {
		q += ` AND consumer = ?`
		args = append(args, consumer)
	}
	if !since.IsZero() {
		q += ` AND created_at >= ?`
		args = append(args, since.Unix())
	}
	q += ` ORDER BY created_at DESC, rowid DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	var out []SessionSummary
	for rows.Next() {
		var (
			sum     SessionSummary
			layers  string
			created int64
		)
		if err := rows.Scan(&sum.ID, &sum.Consumer, &sum.Package, &sum.Range, &sum.Version, &sum.Commit, &layers, &created); err != nil {
			rows.Close()
			return nil, err
		}
		sum.Layers = decodeList(layers)
		sum.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, sum)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close() // free the connection before the per-session queries

	for i := range out {
		evs, err := s.SessionAudit(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Queries = len(evs)
		read := map[string]bool{}
		for _, ev := range evs {
			if ev.Op == "entry" || ev.Op == "section" {
				for _, id := range ev.Results {
					read[id] = true
				}
			}
		}
		out[i].FullReads = len(read)
	}
	return out, nil
}
