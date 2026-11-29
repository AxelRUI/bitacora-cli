package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mothylag/bitacora-cli/internal/query"
)

// ErrUnauthorized means the server rejected the token.
var ErrUnauthorized = errors.New("el servidor rechazó el token (inválido, expirado o revocado)")

// Client calls a remote Bitácora API. It implements query.Backend.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

var _ query.Backend = (*Client)(nil)

// NewClient returns a client for the API at baseURL authenticating with
// token. Plain http is only allowed to loopback addresses, so the token never
// travels unencrypted over a network.
func NewClient(baseURL, token string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("URL de API inválida %q (ej. https://bitacora.empresa.com)", baseURL)
	}
	if u.User != nil || u.RawQuery != "" {
		return nil, errors.New("la URL de la API no debe incluir credenciales ni parámetros; usa BITA_TOKEN")
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return nil, fmt.Errorf("la API %s usa http sin cifrar; usa https (http solo se permite en localhost)", u.Host)
	}
	if token == "" {
		return nil, errors.New("falta el token del consumidor (variable BITA_TOKEN)")
	}
	return &Client{base: u, token: token, http: &http.Client{Timeout: 30 * time.Second}}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	u := *c.base
	u.Path = c.base.Path + path
	u.RawQuery = q.Encode()
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("API %s: %w", c.base.Host, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var eb ErrorBody
		_ = json.Unmarshal(data, &eb)
		return decodeError(resp.StatusCode, eb)
	}
	return json.Unmarshal(data, out)
}

// decodeError maps an API error back to the query package's sentinels.
func decodeError(status int, eb ErrorBody) error {
	msg := eb.Error
	if msg == "" {
		msg = http.StatusText(status)
	}
	var base error
	switch eb.Code {
	case CodeUnauthorized:
		return ErrUnauthorized
	case CodeNotFound:
		base = query.ErrNotFound
	case CodeNoVersion:
		base = query.ErrNoVersion
	case CodeBadRequest:
		base = query.ErrBadRequest
	default:
		return fmt.Errorf("API: %s (HTTP %d)", msg, status)
	}
	return &apiError{err: base, msg: msg}
}

func sessionPath(id string, parts ...string) string {
	p := "/v1/sessions/" + url.PathEscape(id)
	for _, s := range parts {
		p += "/" + url.PathEscape(s)
	}
	return p
}

// CreateSession implements query.Backend.
func (c *Client) CreateSession(ctx context.Context, versionRange string) (*query.SessionInfo, error) {
	var out query.SessionInfo
	err := c.do(ctx, http.MethodPost, "/v1/sessions", nil, CreateSessionRequest{Version: versionRange}, &out)
	return &out, err
}

// Index implements query.Backend.
func (c *Client) Index(ctx context.Context, sid string) (*query.Index, error) {
	var out query.Index
	return &out, c.do(ctx, http.MethodGet, sessionPath(sid, "index"), nil, nil, &out)
}

// Section implements query.Backend.
func (c *Client) Section(ctx context.Context, sid, section string) (*query.SectionContent, error) {
	var out query.SectionContent
	return &out, c.do(ctx, http.MethodGet, sessionPath(sid, "sections", section), nil, nil, &out)
}

// Entry implements query.Backend.
func (c *Client) Entry(ctx context.Context, sid, id string) (*query.EntryContent, error) {
	var out query.EntryContent
	return &out, c.do(ctx, http.MethodGet, sessionPath(sid, "entries", id), nil, nil, &out)
}

// Search implements query.Backend.
func (c *Client) Search(ctx context.Context, sid string, req query.SearchRequest) (*query.SearchResults, error) {
	q := url.Values{"q": {req.Query}}
	if req.Section != "" {
		q.Set("section", req.Section)
	}
	if req.IncludeInactive {
		q.Set("include_inactive", "true")
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	var out query.SearchResults
	return &out, c.do(ctx, http.MethodGet, sessionPath(sid, "search"), q, nil, &out)
}
