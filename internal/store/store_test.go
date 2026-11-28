package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "state", FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestTokenLifecycle(t *testing.T) {
	s := open(t)
	secret, tok, err := s.CreateToken("ci", RoleConsumer, []string{"publica"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, "bita_"+tok.ID+"_") {
		t.Fatalf("secret %q does not embed id %q", secret, tok.ID)
	}
	got, err := s.Authenticate(secret)
	if err != nil || got.ID != tok.ID || got.Layers[0] != "publica" {
		t.Fatalf("Authenticate = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "nope", "bita_" + tok.ID + "_wrong", secret + "x", "bita__x"} {
		if _, err := s.Authenticate(bad); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%q: want ErrUnauthorized, got %v", bad, err)
		}
	}
	if err := s.RevokeToken(tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(secret); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked token accepted: %v", err)
	}
	if err := s.RevokeToken("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	list, err := s.ListTokens()
	if err != nil || len(list) != 1 || list[0].RevokedAt == nil {
		t.Fatalf("ListTokens = %+v, %v", list, err)
	}
}

func TestTokenExpires(t *testing.T) {
	s := open(t)
	secret, _, err := s.CreateToken("x", RoleConsumer, []string{"publica"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if _, err := s.Authenticate(secret); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expired token accepted: %v", err)
	}
}

func TestTokenValidation(t *testing.T) {
	s := open(t)
	if _, _, err := s.CreateToken("x", "jefe", []string{"publica"}, 0); err == nil {
		t.Fatal("unknown role accepted")
	}
	if _, _, err := s.CreateToken("x", RoleConsumer, nil, 0); err == nil {
		t.Fatal("token without layers accepted")
	}
}

func TestSessionsAndAudit(t *testing.T) {
	s := open(t)
	sess := &Session{Consumer: LocalConsumer, Package: "p", Range: "latest", Version: "1.0.0", Commit: "abc", Layers: []string{"interna"}}
	if err := s.CreateSession(sess); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSession(sess.ID)
	if err != nil || got.Commit != "abc" || got.Layers[0] != "interna" {
		t.Fatalf("GetSession = %+v, %v", got, err)
	}
	if _, err := s.GetSession("ses_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	for _, ev := range []AuditEvent{
		{SessionID: sess.ID, Consumer: "local", Op: "index"},
		{SessionID: sess.ID, Consumer: "local", Op: "entry", Target: "arch-1", Results: []string{"arch-1"}},
	} {
		if err := s.RecordAudit(ev); err != nil {
			t.Fatal(err)
		}
	}
	evs, err := s.SessionAudit(sess.ID)
	if err != nil || len(evs) != 2 || evs[1].Results[0] != "arch-1" || evs[0].Results == nil {
		t.Fatalf("SessionAudit = %+v, %v", evs, err)
	}
}
