package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/review"
	"github.com/mothylag/bitacora-cli/internal/testpkg"
)

type fakeReviewer struct{ findings []review.Finding }

func (f *fakeReviewer) Name() string { return "fake-model" }
func (f *fakeReviewer) Review(context.Context, []review.Item) ([]review.Finding, error) {
	return f.findings, nil
}

var restEntry = testpkg.Entry{ID: "tech-rest", Section: "decisiones-tecnicas", Layer: "publica", Extra: "tags: [grpc]\n",
	Body: "# Los servicios nuevos usan REST\n\nLa comunicación interna usa REST."}

func TestCheckCommand(t *testing.T) {
	p := testpkg.New(t)
	ctx := context.Background()

	out, err := runCheck(ctx, p.Root, false, &fakeReviewer{})
	if err != nil || !strings.Contains(out, "Formato válido (4 entradas)") || !strings.Contains(out, "nada que revisar") {
		t.Fatalf("clean: %q %v", out, err)
	}

	p.Write(restEntry)
	f := &fakeReviewer{findings: []review.Finding{{Kind: review.Contradiction, Entry: "tech-rest", Related: "arch-pub",
		Explanation: "Tu entrada indica REST para comunicación interna; arch-pub dice gRPC.", Confidence: review.High,
		Suggestion: "marcar arch-pub como reemplazada o limitar el scope."}}}
	out, err = runCheck(ctx, p.Root, false, f)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Revisión semántica (fake-model) contra la versión 1.0.0: 1 entrada(s) cambiada(s)",
		"⚠ Posible contradicción entre tech-rest y arch-pub (arquitectura), confianza alta:",
		`"La comunicación interna usa gRPC"`,
		"Sugerencia: marcar arch-pub",
		"decide tú",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}

	out, err = runCheck(ctx, p.Root, true, f)
	if err != nil || !strings.Contains(out, "Revisión semántica omitida: se pidió --local") {
		t.Fatalf("--local: %q %v", out, err)
	}

	// review.provider none in settings.json.
	s, _ := bitpkg.LoadSettings(p.Root)
	s.Review = &bitpkg.ReviewSettings{Provider: bitpkg.ReviewNone}
	if err := bitpkg.SaveSettings(p.Root, s); err != nil {
		t.Fatal(err)
	}
	out, err = runCheck(ctx, p.Root, false, nil)
	if err != nil || !strings.Contains(out, "desactivada en .bitacora/settings.json") {
		t.Fatalf("provider none: %q %v", out, err)
	}

	// Invalid entries: report printed and the command fails.
	bad := filepath.Join(bitpkg.PackagePath(p.Root), "context", "arquitectura", "arch-bad.md")
	if err := os.WriteFile(bad, []byte("---\nid: otra\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = runCheck(ctx, p.Root, true, nil)
	if !errors.Is(err, errCheckFailed) || !strings.Contains(out, "✘ Entradas inválidas (1)") {
		t.Fatalf("invalid: %q %v", out, err)
	}
}

func TestReviewSettingsValidation(t *testing.T) {
	bad := []bitpkg.ReviewSettings{
		{Provider: "openai"},
		{Provider: bitpkg.ReviewCommand},
		{Effort: "extremo"},
		{MinConfidence: "total"},
		{MaxRelated: -1},
	}
	for _, r := range bad {
		if err := r.Validate(); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	ok := bitpkg.ReviewSettings{Provider: bitpkg.ReviewCommand, Command: []string{"revisor", "--x"}, Effort: "medium", MinConfidence: "baja", MaxRelated: 3}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
}
