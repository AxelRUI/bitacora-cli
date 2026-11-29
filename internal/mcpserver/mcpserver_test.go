package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mothylag/bitacora-cli/internal/query"
	"github.com/mothylag/bitacora-cli/internal/store"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

func connect(t *testing.T, b query.Backend, opts Options) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	srv := New(b, opts)
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			out.WriteString(tc.Text)
		}
	}
	return out.String(), res.IsError
}

func TestToolsAndResource(t *testing.T) {
	p := testpkg.New(t)
	cs := connect(t, p.Svc.For(query.LocalPrincipal()), Options{})
	ctx := context.Background()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 3 {
		t.Fatalf("tools = %d", len(tools.Tools))
	}

	idx, isErr := call(t, cs, ToolIndex, nil)
	if isErr || !strings.Contains(idx, "pagos @ 1.0.0") || !strings.Contains(idx, "## Siempre aplica") ||
		!strings.Contains(idx, "`bus-int`") || strings.Contains(idx, "tech-old") {
		t.Fatalf("index:\n%s", idx)
	}

	entry, isErr := call(t, cs, ToolRead, map[string]any{"id": "tech-old"})
	if isErr || !strings.Contains(entry, "NO está vigente") || !strings.Contains(entry, "tech-new") {
		t.Fatalf("read old:\n%s", entry)
	}
	sec, isErr := call(t, cs, ToolRead, map[string]any{"section": "decisiones-tecnicas"})
	if isErr || !strings.Contains(sec, "Los servicios nuevos usan gRPC") || strings.Contains(sec, "Los servicios usan REST") {
		t.Fatalf("read section:\n%s", sec)
	}
	if msg, isErr := call(t, cs, ToolRead, map[string]any{}); !isErr || !strings.Contains(msg, "id o section") {
		t.Fatalf("read without args: %v %s", isErr, msg)
	}
	if msg, isErr := call(t, cs, ToolRead, map[string]any{"id": "nope"}); !isErr || !strings.Contains(msg, ToolIndex) {
		t.Fatalf("read missing: %v %s", isErr, msg)
	}

	found, isErr := call(t, cs, ToolSearch, map[string]any{"query": "reintentos cobro"})
	if isErr || !strings.Contains(found, "bus-int") {
		t.Fatalf("search:\n%s", found)
	}

	rr, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: IndexURI})
	if err != nil || len(rr.Contents) != 1 || !strings.Contains(rr.Contents[0].Text, "pagos @ 1.0.0") {
		t.Fatalf("resource = %+v, %v", rr, err)
	}
}

func TestOneSessionPerConnection(t *testing.T) {
	p := testpkg.New(t)
	cs := connect(t, p.Svc.For(query.LocalPrincipal()), Options{})
	first, _ := call(t, cs, ToolIndex, nil)

	// Publishing a new version mid-connection does not change what is served.
	p.Write(testpkg.Entry{ID: "conv-new", Section: "convenciones", Layer: "publica", Body: "# Nueva convención"})
	p.Commit("v1.1.0")
	second, _ := call(t, cs, ToolIndex, nil)
	if first != second || strings.Contains(second, "conv-new") {
		t.Fatalf("session changed mid-connection:\n%s\n---\n%s", first, second)
	}
	if msg, isErr := call(t, cs, ToolRead, map[string]any{"id": "conv-new"}); !isErr {
		t.Fatalf("newer entry visible: %s", msg)
	}
}

func TestConsumerLayers(t *testing.T) {
	p := testpkg.New(t)
	secret, _, err := p.Store.CreateToken("x", store.RoleConsumer, []string{"publica"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := p.Store.Authenticate(secret)
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, p.Svc.For(query.Principal{Consumer: tok.ID, Layers: tok.Layers}), Options{VersionRange: "1.0.0"})
	idx, _ := call(t, cs, ToolIndex, nil)
	if strings.Contains(idx, "bus-int") {
		t.Fatalf("internal entry in index:\n%s", idx)
	}
	if _, isErr := call(t, cs, ToolRead, map[string]any{"id": "bus-int"}); !isErr {
		t.Fatal("internal entry readable")
	}
}

func TestBadRangeIsReportedAndRetried(t *testing.T) {
	p := testpkg.New(t)
	cs := connect(t, p.Svc.For(query.LocalPrincipal()), Options{VersionRange: "^7"})
	msg, isErr := call(t, cs, ToolIndex, nil)
	if !isErr || !strings.Contains(msg, "no se pudo abrir la sesión") {
		t.Fatalf("got %v %s", isErr, msg)
	}
}
