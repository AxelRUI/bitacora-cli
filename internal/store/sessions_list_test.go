package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestListSessions(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state", FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	mk := func(consumer string, at time.Time) *Session {
		s.now = func() time.Time { return at }
		sess := &Session{Consumer: consumer, Package: "p", Version: "1.0.0", Layers: []string{"publica"}}
		if err := s.CreateSession(sess); err != nil {
			t.Fatal(err)
		}
		return sess
	}
	old := mk("local", base)
	recent := mk("tok_1", base.Add(2*time.Hour))
	for _, ev := range []AuditEvent{
		{SessionID: recent.ID, Consumer: "tok_1", Op: "index"},
		{SessionID: recent.ID, Consumer: "tok_1", Op: "entry", Target: "a", Results: []string{"a"}},
		{SessionID: recent.ID, Consumer: "tok_1", Op: "entry", Target: "a", Results: []string{"a"}},
	} {
		if err := s.RecordAudit(ev); err != nil {
			t.Fatal(err)
		}
	}

	all, err := s.ListSessions("", time.Time{}, 10)
	if err != nil || len(all) != 2 || all[0].ID != recent.ID || all[1].ID != old.ID {
		t.Fatalf("orden o cantidad inesperados: %+v err=%v", all, err)
	}
	if all[0].Queries != 3 || all[0].FullReads != 1 {
		t.Fatalf("conteos = %d consultas, %d lecturas; quería 3 y 1 (la misma entrada leída dos veces cuenta una)", all[0].Queries, all[0].FullReads)
	}
	if got, _ := s.ListSessions("local", time.Time{}, 10); len(got) != 1 || got[0].ID != old.ID {
		t.Fatalf("filtro por consumidor: %+v", got)
	}
	if got, _ := s.ListSessions("", base.Add(time.Hour), 10); len(got) != 1 || got[0].ID != recent.ID {
		t.Fatalf("filtro since: %+v", got)
	}
	if got, _ := s.ListSessions("", time.Time{}, 1); len(got) != 1 {
		t.Fatalf("limit: %+v", got)
	}
}
