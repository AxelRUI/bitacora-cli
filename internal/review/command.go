package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// CommandTimeout bounds an external reviewer run.
const CommandTimeout = 5 * time.Minute

// CommandProtocol is the version of the JSON exchanged with an external
// reviewer.
const CommandProtocol = 1

// Command reviews entries with an external program (any provider or a local
// model). It receives on stdin
//
//	{"version": 1, "items": [{"entry": {...}, "related": [{...}, ...]}, ...]}
//
// where each entry has id, section, status, layer, scope, tags, author,
// title and body, and must print on stdout
//
//	{"findings": [{"kind": "contradiccion|duplicado|refinamiento",
//	  "entry": "<id cambiada>", "related": "<id relacionada>",
//	  "explanation": "...", "confidence": "alta|media|baja",
//	  "suggestion": "..."}]}
//
// A non-zero exit is an error; stderr is included in it. The program inherits
// the environment, so it can read its own credentials.
type Command struct {
	Argv    []string
	Timeout time.Duration
}

// Name implements Reviewer.
func (c *Command) Name() string { return strings.Join(c.Argv, " ") }

// Review implements Reviewer.
func (c *Command) Review(ctx context.Context, items []Item) ([]Finding, error) {
	if len(c.Argv) == 0 {
		return nil, fmt.Errorf("%w: falta review.command", ErrUnavailable)
	}
	path, err := exec.LookPath(c.Argv[0])
	if err != nil {
		return nil, fmt.Errorf("%w: no se encontró el comando %q", ErrUnavailable, c.Argv[0])
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = CommandTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	input, err := json.Marshal(struct {
		Version int    `json:"version"`
		Items   []Item `json:"items"`
	}{CommandProtocol, items})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, c.Argv[1:]...)
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("el revisor %q no respondió en %s", c.Argv[0], timeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[:500] + "…"
		}
		return nil, fmt.Errorf("el revisor %q falló: %v: %s", c.Argv[0], err, msg)
	}
	var out struct {
		Findings []Finding `json:"findings"`
	}
	dec := json.NewDecoder(&stdout)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("el revisor %q devolvió JSON inválido: %w", c.Argv[0], err)
	}
	return sanitize(items, out.Findings)
}
