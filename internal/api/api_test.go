package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/query"
	"github.com/mothylag/bitacora-cli/internal/store"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

func serve(t *testing.T) (*testpkg.Package, *httptest.Server) {
	t.Helper()
	p := testpkg.New(t)
	srv := httptest.NewServer(NewHandler(p.Svc, p.Store, nil))
	t.Cleanup(srv.Close)
	return p, srv
}

func token(t *testing.T, st *store.Store, layers ...string) string {
	t.Helper()
	secret, _, err := st.CreateToken("test", store.RoleConsumer, layers, 0)
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func client(t *testing.T, url, tok string) *Client {
	t.Helper()
	c, err := NewClient(url, tok)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEndToEnd(t *testing.T) {
	p, srv := serve(t)
	ctx := context.Background()
	c := client(t, srv.URL, token(t, p.Store, "publica"))

	info, err := c.CreateSession(ctx, "^1")
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "1.0.0" || info.Package != "pagos" || len(info.Index.Critical) != 1 {
		t.Fatalf("session = %+v", info)
	}
	if _, err := c.Entry(ctx, info.SessionID, "bus-int"); !errors.Is(err, query.ErrNotFound) {
		t.Fatalf("internal entry over API: %v", err)
	}
	e, err := c.Entry(ctx, info.SessionID, "tech-old")
	if err != nil || e.Entry.Status != "superseded" || e.SupersededBy[0] != "tech-new" {
		t.Fatalf("entry = %+v, %v", e, err)
	}
	sec, err := c.Section(ctx, info.SessionID, "decisiones-tecnicas")
	if err != nil || len(sec.Entries) != 1 || sec.Entries[0].ID != "tech-new" {
		t.Fatalf("section = %+v, %v", sec, err)
	}
	res, err := c.Search(ctx, info.SessionID, query.SearchRequest{Query: "REST", IncludeInactive: true, Limit: 1})
	if err != nil || len(res.Hits) != 1 {
		t.Fatalf("search = %+v, %v", res, err)
	}
	if _, err := c.CreateSession(ctx, "^9"); !errors.Is(err, query.ErrNoVersion) {
		t.Fatalf("want ErrNoVersion, got %v", err)
	}
	if _, err := c.Search(ctx, info.SessionID, query.SearchRequest{Query: ""}); !errors.Is(err, query.ErrBadRequest) {
		t.Fatalf("want ErrBadRequest, got %v", err)
	}

	// A session is bound to its token, even for a more privileged one.
	admin := client(t, srv.URL, token(t, p.Store, "publica", "socios", "interna"))
	if _, err := admin.Index(ctx, info.SessionID); !errors.Is(err, query.ErrNotFound) {
		t.Fatalf("session used by another token: %v", err)
	}
}

func TestAuthRequired(t *testing.T) {
	p, srv := serve(t)
	ctx := context.Background()
	tok := token(t, p.Store, "publica")

	bad := client(t, srv.URL, "bita_nope_nope")
	if _, err := bad.CreateSession(ctx, ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("want ErrUnauthorized, got %v", err)
	}

	// No header; token in the URL is ignored.
	resp, err := http.Post(srv.URL+"/v1/sessions?token="+tok, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	// Revocation takes effect immediately, also for existing sessions.
	c := client(t, srv.URL, tok)
	info, err := c.CreateSession(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	list, _ := p.Store.ListTokens()
	if err := p.Store.RevokeToken(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Index(ctx, info.SessionID); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked token still works: %v", err)
	}
}

func TestBadRequests(t *testing.T) {
	p, srv := serve(t)
	tok := token(t, p.Store, "publica")
	cases := []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/v1/sessions", `{"version": 1}`, 400},
		{"POST", "/v1/sessions", `{"nope": "x"}`, 400},
		{"POST", "/v1/sessions", `{"version": ">=1"}`, 400},
		{"GET", "/v1/sessions/ses_x/index", "", 404},
		{"GET", "/v1/nada", "", 404},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest(tc.method, srv.URL+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s %s %s: status %d, want %d", tc.method, tc.path, tc.body, resp.StatusCode, tc.want)
		}
	}
	// Search parameter validation.
	c := client(t, srv.URL, tok)
	info, err := c.CreateSession(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/v1/sessions/"+info.SessionID+"/search?q=grpc&limit=0", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("limit=0: status %d", resp.StatusCode)
	}
}

func TestClientRefusesPlainHTTPRemote(t *testing.T) {
	if _, err := NewClient("http://bitacora.example.com", "bita_x_y"); err == nil {
		t.Fatal("plain http to a remote host accepted")
	}
	if _, err := NewClient("https://u:p@bitacora.example.com", "bita_x_y"); err == nil {
		t.Fatal("credentials in URL accepted")
	}
	if _, err := NewClient("https://bitacora.example.com", ""); err == nil {
		t.Fatal("missing token accepted")
	}
	for _, ok := range []string{"http://localhost:7420", "http://127.0.0.1:1", "https://bitacora.example.com/base/"} {
		if _, err := NewClient(ok, "bita_x_y"); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}
