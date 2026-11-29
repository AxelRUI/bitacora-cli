package query

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/mothylag/bitacora-cli/internal/bitpkg"
	"github.com/mothylag/bitacora-cli/internal/git"
	"github.com/mothylag/bitacora-cli/internal/store"
	"github.com/mothylag/bitacora-cli/internal/version"
)

// MainBranch is the package repo branch read when there are no published
// versions, or when a session asks for range "main".
const MainBranch = "main"

// Principal is who is asking. The server derives it from the credential;
// it never comes from the request body.
type Principal struct {
	// Consumer is the token ID, or store.LocalConsumer.
	Consumer string
	// Layers the consumer may read. Ignored when AllLayers is set.
	Layers []string
	// AllLayers grants every layer of the package (local owner access).
	AllLayers bool
}

// LocalPrincipal is the package owner querying their own checkout without a
// token (e.g. `bita mcp` over stdio).
func LocalPrincipal() Principal {
	return Principal{Consumer: store.LocalConsumer, AllLayers: true}
}

// Service answers queries for one package.
type Service struct {
	repo  *git.Repo
	store *store.Store

	mu    sync.Mutex
	cache map[string]*Snapshot // by commit SHA; snapshots are immutable

	// OnWarnings, if set, is called once per loaded snapshot that has invalid
	// entries (e.g. to log them on the server).
	OnWarnings func(commit string, warnings []string)
}

// NewService opens the package at root (its .bitacora/ repository) and uses st
// for sessions and audit.
func NewService(root string, st *store.Store) (*Service, error) {
	repo, err := git.Open(bitpkg.PackagePath(root))
	if errors.Is(err, git.ErrNotRepo) {
		return nil, fmt.Errorf("no hay un paquete de Bitácora en %s (ejecuta bita init)", root)
	}
	if err != nil {
		return nil, err
	}
	return &Service{repo: repo, store: st, cache: map[string]*Snapshot{}}, nil
}

// For returns a Backend that queries as principal p.
func (s *Service) For(p Principal) Backend { return &boundBackend{s: s, p: p} }

func (s *Service) snapshot(sha string) (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if snap, ok := s.cache[sha]; ok {
		return snap, nil
	}
	snap, err := loadSnapshot(s.repo, sha)
	if err != nil {
		return nil, err
	}
	s.cache[sha] = snap
	if len(snap.Warnings) > 0 && s.OnWarnings != nil {
		s.OnWarnings(sha, snap.Warnings)
	}
	return snap, nil
}

// resolve turns a version range into (version, commit).
func (s *Service) resolve(rangeStr string) (string, string, error) {
	if rangeStr == MainBranch {
		return s.resolveMain()
	}
	r, err := version.ParseRange(rangeStr)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	tags, err := s.repo.Tags()
	if err != nil {
		return "", "", err
	}
	published := false
	for _, t := range tags {
		if _, ok := version.ParseTag(t); ok {
			published = true
			break
		}
	}
	if !published && r.String() == "latest" {
		// Nothing published yet: serve the tip of main, clearly labeled.
		return s.resolveMain()
	}
	v, tag, ok := version.Highest(r, tags)
	if !ok {
		return "", "", fmt.Errorf("%w: %q", ErrNoVersion, r.String())
	}
	sha, err := s.repo.ResolveCommit("refs/tags/" + tag)
	if err != nil {
		return "", "", err
	}
	return v.String(), sha, nil
}

func (s *Service) resolveMain() (string, string, error) {
	sha, err := s.repo.ResolveCommit("refs/heads/" + MainBranch)
	if errors.Is(err, git.ErrUnknownRef) {
		return "", "", fmt.Errorf("%w: el paquete no tiene commits en %s", ErrNoVersion, MainBranch)
	}
	if err != nil {
		return "", "", err
	}
	return UnpublishedVersion, sha, nil
}

// session loads a session the principal owns, with the view it may read.
func (s *Service) session(p Principal, id string) (*store.Session, view, error) {
	sess, err := s.store.GetSession(id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && sess.Consumer != p.Consumer) {
		// Someone else's session looks exactly like a missing one.
		return nil, view{}, fmt.Errorf("sesión %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, view{}, err
	}
	snap, err := s.snapshot(sess.Commit)
	if err != nil {
		return nil, view{}, err
	}
	// Effective layers: those recorded at session start, narrowed by what the
	// principal may read now.
	allowed := map[string]bool{}
	for _, l := range p.Layers {
		allowed[l] = true
	}
	layers := map[string]bool{}
	for _, l := range sess.Layers {
		if p.AllLayers || allowed[l] {
			layers[l] = true
		}
	}
	return sess, view{snap: snap, layers: layers}, nil
}

func (s *Service) audit(p Principal, sessionID, op, target string, results []string) error {
	if err := s.store.RecordAudit(store.AuditEvent{
		SessionID: sessionID, Consumer: p.Consumer, Op: op, Target: target, Results: results,
	}); err != nil {
		// Fail closed: an unaudited answer is not given.
		return fmt.Errorf("auditoría: %w", err)
	}
	return nil
}

// CreateSession implements Backend for principal p.
func (s *Service) CreateSession(p Principal, versionRange string) (*SessionInfo, error) {
	ver, sha, err := s.resolve(versionRange)
	if err != nil {
		return nil, err
	}
	snap, err := s.snapshot(sha)
	if err != nil {
		return nil, err
	}
	var layers []string
	for _, l := range snap.Config.Layers {
		if p.AllLayers || bitpkgContains(p.Layers, l) {
			layers = append(layers, l)
		}
	}
	rng := versionRange
	if rng == "" {
		rng = "latest"
	}
	sess := &store.Session{
		Consumer: p.Consumer, Package: snap.Config.Name, Range: rng,
		Version: ver, Commit: sha, Layers: layers,
	}
	if err := s.store.CreateSession(sess); err != nil {
		return nil, err
	}
	idx, err := s.Index(p, sess.ID)
	if err != nil {
		return nil, err
	}
	return &SessionInfo{SessionID: sess.ID, Package: sess.Package, Version: ver, Commit: sha, Index: idx}, nil
}

// Index implements Backend for principal p.
func (s *Service) Index(p Principal, sessionID string) (*Index, error) {
	sess, v, err := s.session(p, sessionID)
	if err != nil {
		return nil, err
	}
	idx := &Index{SessionID: sess.ID, Package: sess.Package, Version: sess.Version, Commit: sess.Commit,
		Critical: []IndexEntry{}, Sections: []IndexSection{}}
	bySection := map[string]*IndexSection{}
	for _, name := range v.snap.Config.Sections {
		idx.Sections = append(idx.Sections, IndexSection{Name: name, Description: bitpkg.SectionDescription(name), Entries: []IndexEntry{}})
	}
	for i := range idx.Sections {
		bySection[idx.Sections[i].Name] = &idx.Sections[i]
	}
	var listed []string
	for _, e := range v.entries() {
		if e.Status != bitpkg.StatusActive {
			continue
		}
		ie := IndexEntry{ID: e.ID, Title: e.Title, Tags: e.Tags}
		if e.Critical {
			idx.Critical = append(idx.Critical, ie)
		}
		sec := bySection[e.Section]
		sec.Entries = append(sec.Entries, ie)
		listed = append(listed, e.ID)
	}
	return idx, s.audit(p, sess.ID, "index", "", listed)
}

// Section implements Backend for principal p.
func (s *Service) Section(p Principal, sessionID, name string) (*SectionContent, error) {
	sess, v, err := s.session(p, sessionID)
	if err != nil {
		return nil, err
	}
	if !bitpkgContains(v.snap.Config.Sections, name) {
		return nil, fmt.Errorf("sección %q: %w", name, ErrNotFound)
	}
	out := &SectionContent{SessionID: sess.ID, Version: sess.Version, Name: name,
		Description: bitpkg.SectionDescription(name), Entries: []*bitpkg.Entry{}}
	var ids []string
	for _, e := range v.entries() {
		if e.Section == name && e.Status == bitpkg.StatusActive {
			out.Entries = append(out.Entries, e)
			ids = append(ids, e.ID)
		}
	}
	return out, s.audit(p, sess.ID, "section", name, ids)
}

// Entry implements Backend for principal p.
func (s *Service) Entry(p Principal, sessionID, id string) (*EntryContent, error) {
	sess, v, err := s.session(p, sessionID)
	if err != nil {
		return nil, err
	}
	e, ok := v.get(id)
	if !ok {
		// Record the miss too: it shows what the agent looked for.
		if err := s.audit(p, sess.ID, "entry", id, nil); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("entrada %q: %w", id, ErrNotFound)
	}
	out := &EntryContent{SessionID: sess.ID, Version: sess.Version, Entry: e, SupersededBy: v.supersededBy(id)}
	return out, s.audit(p, sess.ID, "entry", id, []string{id})
}

// Search implements Backend for principal p.
func (s *Service) Search(p Principal, sessionID string, req SearchRequest) (*SearchResults, error) {
	sess, v, err := s.session(p, sessionID)
	if err != nil {
		return nil, err
	}
	if len(terms(req.Query)) == 0 {
		return nil, fmt.Errorf("%w: la búsqueda necesita al menos una palabra de 2 o más letras", ErrBadRequest)
	}
	if req.Section != "" && !bitpkgContains(v.snap.Config.Sections, req.Section) {
		return nil, fmt.Errorf("sección %q: %w", req.Section, ErrNotFound)
	}
	hits := search(v.entries(), req)
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	target := req.Query
	if req.Section != "" {
		target += " [sección " + req.Section + "]"
	}
	out := &SearchResults{SessionID: sess.ID, Version: sess.Version, Query: req.Query, Hits: hits}
	return out, s.audit(p, sess.ID, "search", target, ids)
}

func bitpkgContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// boundBackend is the Service seen by one principal.
type boundBackend struct {
	s *Service
	p Principal
}

func (b *boundBackend) CreateSession(_ context.Context, r string) (*SessionInfo, error) {
	return b.s.CreateSession(b.p, r)
}
func (b *boundBackend) Index(_ context.Context, id string) (*Index, error) { return b.s.Index(b.p, id) }
func (b *boundBackend) Section(_ context.Context, id, name string) (*SectionContent, error) {
	return b.s.Section(b.p, id, name)
}
func (b *boundBackend) Entry(_ context.Context, id, entryID string) (*EntryContent, error) {
	return b.s.Entry(b.p, id, entryID)
}
func (b *boundBackend) Search(_ context.Context, id string, req SearchRequest) (*SearchResults, error) {
	return b.s.Search(b.p, id, req)
}
