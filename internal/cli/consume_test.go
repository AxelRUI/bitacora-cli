package cli

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mothylag/bitacora-cli/internal/api"
	"github.com/mothylag/bitacora-cli/internal/mcpserver"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

var secretRe = regexp.MustCompile(`bita_[a-z0-9]+_[a-z0-9]+`)

func createToken(t *testing.T, dir, layers string) (secret, id string) {
	t.Helper()
	out, err := runTokenCreate(dir, "ci", "consumidor", layers, "30d")
	if err != nil {
		t.Fatal(err)
	}
	secret = secretRe.FindString(out)
	if secret == "" {
		t.Fatalf("no secret in output:\n%s", out)
	}
	id = strings.SplitN(strings.TrimPrefix(secret, "bita_"), "_", 2)[0]
	return secret, id
}

func TestTokenCommands(t *testing.T) {
	p := testpkg.New(t)
	_, id := createToken(t, p.Root, "publica, socios")

	if _, err := runTokenCreate(p.Root, "x", "consumidor", "secreta", "30d"); err == nil || !strings.Contains(err.Error(), "secreta") {
		t.Fatalf("unknown layer: %v", err)
	}
	if _, err := runTokenCreate(p.Root, "x", "jefe", "publica", "30d"); err == nil {
		t.Fatal("unknown role accepted")
	}
	for _, bad := range []string{"0d", "-1h", "mañana", ""} {
		if _, err := runTokenCreate(p.Root, "x", "consumidor", "publica", bad); err == nil {
			t.Errorf("--expires %q accepted", bad)
		}
	}

	list, err := runTokenList(p.Root, time.Now())
	if err != nil || !strings.Contains(list, id) || !strings.Contains(list, "publica,socios") || strings.Contains(list, "bita_") {
		t.Fatalf("list:\n%s\n%v", list, err)
	}
	if _, err := runTokenRevoke(p.Root, id); err != nil {
		t.Fatal(err)
	}
	list, _ = runTokenList(p.Root, time.Now())
	if !strings.Contains(list, "revocado") {
		t.Fatalf("list after revoke:\n%s", list)
	}
	if _, err := runTokenRevoke(p.Root, "nope"); err == nil {
		t.Fatal("revoking a missing token succeeded")
	}
}

func TestMCPAndSessionShow(t *testing.T) {
	p := testpkg.New(t)
	secret, id := createToken(t, p.Root, "publica")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- runMCP(ctx, p.Root, "", "", secret, st) }()

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: mcpserver.ToolIndex})
	if err != nil {
		t.Fatal(err)
	}
	idx := res.Content[0].(*mcp.TextContent).Text
	sid := regexp.MustCompile(`ses_[a-z0-9]+`).FindString(idx)
	if sid == "" || strings.Contains(idx, "bus-int") {
		t.Fatalf("index:\n%s", idx)
	}
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: mcpserver.ToolRead, Arguments: map[string]any{"id": "arch-pub"}}); err != nil {
		t.Fatal(err)
	}
	cs.Close()
	cancel()
	<-done

	out, err := runSessionShow(p.Root, sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"versión:    1.0.0", "consumidor: " + id, "capas:      publica", "entry", "arch-pub", "Entradas leídas completas (1): arch-pub"} {
		if !strings.Contains(out, want) {
			t.Fatalf("session show missing %q:\n%s", want, out)
		}
	}
	if _, err := runSessionShow(p.Root, "ses_nope"); err == nil {
		t.Fatal("missing session shown")
	}
}

func TestMCPRejectsBadConfig(t *testing.T) {
	p := testpkg.New(t)
	ctx := context.Background()
	if err := runMCP(ctx, p.Root, ">=1", "", "", nil); err == nil {
		t.Fatal("bad range accepted")
	}
	if err := runMCP(ctx, p.Root, "", "", "bita_bad_token", nil); err == nil {
		t.Fatal("bad local token accepted")
	}
	if err := runMCP(ctx, p.Root, "", "http://remote.example.com", "bita_x_y", nil); err == nil {
		t.Fatal("plain http remote accepted")
	}
	if err := runMCP(ctx, t.TempDir(), "", "", "", nil); err == nil || !strings.Contains(err.Error(), "bita init") {
		t.Fatalf("no package: %v", err)
	}
}

func TestServe(t *testing.T) {
	p := testpkg.New(t)
	secret, _ := createToken(t, p.Root, "publica")

	// Reserve a free port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	var logs bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- runServe(ctx, p.Root, addr, &logs) }()

	base := "http://" + addr
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	c, err := api.NewClient(base, secret)
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.CreateSession(ctx, "")
	if err != nil || info.Version != "1.0.0" {
		t.Fatalf("session = %+v, %v", info, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), secret) {
		t.Fatal("token leaked into logs")
	}
	if !strings.Contains(logs.String(), "/v1/sessions") {
		t.Fatalf("requests not logged:\n%s", logs.String())
	}
}

func TestTokenLayers(t *testing.T) {
	p := testpkg.New(t)
	createToken(t, p.Root, "publica,interna")
	_, revoked := createToken(t, p.Root, "interna")
	if _, err := runTokenRevoke(p.Root, revoked); err != nil {
		t.Fatal(err)
	}
	out, err := runTokenLayers(p.Root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.MustCompile(`(?s)publica\s+1\s*\n\s*socios\s+0\s*\n\s*interna\s+1\s*\n`)
	if !want.MatchString(out) || !strings.Contains(out, "--layers publica,socios,interna") {
		t.Fatalf("output:\n%s", out)
	}
}
