// Package api exposes the query service over HTTP (the consumption API,
// handoff §8) and provides a client for it.
//
// Every route except /healthz requires `Authorization: Bearer <token>`. The
// token determines the consumer and its layers; nothing in the request can
// widen them. Credentials are accepted only in that header, never in the URL,
// and are never logged.
//
// Routes (v1):
//
//	POST /v1/sessions                          {"version": "^1.2"} → SessionInfo
//	GET  /v1/sessions/{sid}/index              → Index
//	GET  /v1/sessions/{sid}/sections/{section} → SectionContent
//	GET  /v1/sessions/{sid}/entries/{id}       → EntryContent
//	GET  /v1/sessions/{sid}/search?q=…&section=…&include_inactive=true&limit=N → SearchResults
//	GET  /healthz
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mothylag/bitacora-cli/internal/query"
	"github.com/mothylag/bitacora-cli/internal/store"
)

// Error codes returned in the JSON error body, so clients can tell failures
// apart without parsing messages.
const (
	CodeUnauthorized = "unauthorized"
	CodeNotFound     = "not_found"
	CodeNoVersion    = "no_version"
	CodeBadRequest   = "bad_request"
	CodeInternal     = "internal"
)

// ErrorBody is the JSON body of every error response.
type ErrorBody struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

// CreateSessionRequest is the body of POST /v1/sessions.
type CreateSessionRequest struct {
	// Version is a version range (latest, 1.2.3, ^1.2, ~1.2, 1.x) or "main".
	Version string `json:"version"`
}

const maxBody = 64 << 10

// Server serves the API for one package.
type Server struct {
	svc   *query.Service
	store *store.Store
	log   *slog.Logger
}

// NewHandler returns the API's HTTP handler.
func NewHandler(svc *query.Service, st *store.Store, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Server{svc: svc, store: st, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.Handle("POST /v1/sessions", s.auth(s.createSession))
	mux.Handle("GET /v1/sessions/{sid}/index", s.auth(s.index))
	mux.Handle("GET /v1/sessions/{sid}/sections/{section}", s.auth(s.section))
	mux.Handle("GET /v1/sessions/{sid}/entries/{id}", s.auth(s.entry))
	mux.Handle("GET /v1/sessions/{sid}/search", s.auth(s.search))
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, CodeNotFound, "ruta no encontrada")
	})
	return s.logRequests(mux)
}

type handler func(w http.ResponseWriter, r *http.Request, b query.Backend) error

type ctxKey struct{}

// auth authenticates the bearer token and binds the backend to its consumer.
func (s *Server) auth(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secret, ok := bearer(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="bitacora"`)
			writeError(w, http.StatusUnauthorized, CodeUnauthorized, "falta el header Authorization: Bearer <token>")
			return
		}
		tok, err := s.store.Authenticate(secret)
		if err != nil {
			if errors.Is(err, store.ErrUnauthorized) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="bitacora", error="invalid_token"`)
				writeError(w, http.StatusUnauthorized, CodeUnauthorized, err.Error())
				return
			}
			s.fail(w, r, err)
			return
		}
		if rec, ok := r.Context().Value(ctxKey{}).(*logRecord); ok {
			rec.consumer = tok.ID
		}
		b := s.svc.For(query.Principal{Consumer: tok.ID, Layers: tok.Layers})
		if err := h(w, r, b); err != nil {
			s.fail(w, r, err)
		}
	})
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	scheme, token, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request, b query.Backend) error {
	var req CreateSessionRequest
	if r.ContentLength != 0 {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return badRequest("cuerpo JSON inválido: " + err.Error())
		}
	}
	info, err := b.CreateSession(r.Context(), req.Version)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, info)
	return nil
}

func (s *Server) index(w http.ResponseWriter, r *http.Request, b query.Backend) error {
	idx, err := b.Index(r.Context(), r.PathValue("sid"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, idx)
	return nil
}

func (s *Server) section(w http.ResponseWriter, r *http.Request, b query.Backend) error {
	sec, err := b.Section(r.Context(), r.PathValue("sid"), r.PathValue("section"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, sec)
	return nil
}

func (s *Server) entry(w http.ResponseWriter, r *http.Request, b query.Backend) error {
	e, err := b.Entry(r.Context(), r.PathValue("sid"), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, e)
	return nil
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, b query.Backend) error {
	q := r.URL.Query()
	req := query.SearchRequest{Query: q.Get("q"), Section: q.Get("section")}
	if v := q.Get("include_inactive"); v != "" {
		inc, err := strconv.ParseBool(v)
		if err != nil {
			return badRequest("include_inactive debe ser true o false")
		}
		req.IncludeInactive = inc
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return badRequest("limit debe ser un entero positivo")
		}
		req.Limit = n
	}
	res, err := b.Search(r.Context(), r.PathValue("sid"), req)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func badRequest(msg string) error { return &apiError{err: query.ErrBadRequest, msg: msg} }

type apiError struct {
	err error
	msg string
}

func (e *apiError) Error() string { return e.msg }
func (e *apiError) Unwrap() error { return e.err }

// fail maps a domain error to an HTTP response. Internal errors are logged
// and answered with a generic message.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, query.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, err.Error())
	case errors.Is(err, query.ErrNoVersion):
		writeError(w, http.StatusNotFound, CodeNoVersion, err.Error())
	case errors.Is(err, query.ErrBadRequest):
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
	default:
		s.log.Error("error interno", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, CodeInternal, "error interno del servidor")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, ErrorBody{Code: code, Error: msg})
}

// --- request log ------------------------------------------------------------

type logRecord struct {
	status   int
	consumer string
}

type statusWriter struct {
	http.ResponseWriter
	rec *logRecord
}

func (w *statusWriter) WriteHeader(code int) {
	w.rec.status = code
	w.ResponseWriter.WriteHeader(code)
}

// logRequests logs method, path (without query string, which may contain
// search text), status, consumer and duration. Headers are never logged.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &logRecord{status: http.StatusOK}
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, rec))
		next.ServeHTTP(&statusWriter{ResponseWriter: w, rec: rec}, r)
		s.log.Info("petición", "method", r.Method, "path", r.URL.Path, "status", rec.status,
			"consumer", rec.consumer, "ms", time.Since(start).Milliseconds())
	})
}
