package tagging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
)

// CommandTimeout bounds an external tagger run.
const CommandTimeout = 10 * time.Minute

// CommandProtocol is the version of the JSON exchanged with an external tagger.
const CommandProtocol = 1

// Command suggests tags with an external program (any provider, a local model,
// or the `claude` CLI with a Claude Code login). It receives on stdin
//
//	{"version": 1, "task": "tags",
//	 "vocabulary": [{"tag": "ui", "count": 3}, ...],
//	 "entries": [{"id": ..., "section": ..., "tags": [...], "title": ..., "body": ...}, ...]}
//
// and must print on stdout
//
//	{"suggestions": [{"entry": "<id>", "tags": ["ui", "react"]}]}
//
// A non-zero exit is an error; stderr is included in it. The program inherits
// the environment, so it can read its own credentials. See
// examples/tags-with-claude-code.ps1.
type Command struct {
	Argv    []string
	Model   string // exported as BITA_TAGS_MODEL when set
	Timeout time.Duration
}

// Name implements Tagger.
func (c *Command) Name() string { return strings.Join(c.Argv, " ") }

// Suggest implements Tagger: one run with all the entries.
func (c *Command) Suggest(ctx context.Context, entries []*bitpkg.Entry, vocab []VocabTag) ([]Suggestion, error) {
	if len(c.Argv) == 0 {
		return nil, fmt.Errorf("%w: falta review.tagsCommand", ErrUnavailable)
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
		Version    int           `json:"version"`
		Task       string        `json:"task"`
		Vocabulary []VocabTag    `json:"vocabulary"`
		Entries    []promptEntry `json:"entries"`
	}{CommandProtocol, "tags", vocab, promptEntries(entries)})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, c.Argv[1:]...)
	cmd.Stdin = bytes.NewReader(input)
	if c.Model != "" {
		cmd.Env = append(os.Environ(), "BITA_TAGS_MODEL="+c.Model)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%q no respondió en %s", c.Argv[0], timeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[:500] + "…"
		}
		return nil, fmt.Errorf("%q falló: %v: %s", c.Argv[0], err, msg)
	}
	var out struct {
		Suggestions []Suggestion `json:"suggestions"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return nil, fmt.Errorf("%q devolvió JSON inválido: %w", c.Argv[0], err)
	}
	return out.Suggestions, nil
}
