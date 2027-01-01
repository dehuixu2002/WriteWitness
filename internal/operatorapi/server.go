// Package operatorapi serves a loopback, same-origin HTTP API for human
// reviewers backed by separate per-operator database identities. No route in
// this package is registered as an MCP tool.
package operatorapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
)

const (
	sessionCookieName = "ww_session"
	csrfHeaderName    = "X-CSRF-Token"
	MaxRequestBytes   = 4096
	defaultSessionTTL = 10 * time.Minute
	maxSnapshotItems  = 64
)

var (
	ErrConfig      = errors.New("invalid operator API configuration")
	ErrUnavailable = errors.New("unavailable")
	ErrStore       = errors.New("store_error")

	runPattern    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,80}$`)
	handlePattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	etagPattern   = regexp.MustCompile(`^"([1-9][0-9]{0,8})"$`)
)

// ReviewerStore is bound to a single authenticated reviewer identity. Never
// share a single database login across distinct browser operators.
type ReviewerStore interface {
	Active(ctx context.Context, workspace string) (time.Time, error)
	Snapshot(ctx context.Context, workspace, run string, limit int) (proposal.RunSnapshot, error)
	Review(ctx context.Context, workspace, handle string) (proposal.ReviewCard, error)
	Decide(ctx context.Context, workspace, handle string, version int, choice string) (string, error)
	Acknowledge(ctx context.Context, workspace, handle string, version int) (string, error)
	Events(ctx context.Context, workspace, run string, afterSeq int64, limit int) (proposal.ReviewEventBatch, error)
}

type Principal struct {
	OperatorID string
	Workspace  string
	Store      ReviewerStore
	ExpiresAt  time.Time
}

// AuditEntry carries only redacted metadata. Tokens, cookies, CSRF headers,
// credentials and raw note bodies never enter this struct.
type AuditEntry struct {
	RequestID  string
	Method     string
	Route      string
	Status     int
	Code       string
	Version    int
	DurationMS int64
}

type Config struct {
	AllowedHosts          []string
	AllowedOrigin         string
	SecureCookies         bool
	SessionTTL            time.Duration
	StreamPollInterval    time.Duration
	HeartbeatInterval     time.Duration
	StreamWriteTimeout    time.Duration
	StreamMaxBacklog      int64
	StreamBufferSize      int
	MaxStreamsPerOperator int
	Now                   func() time.Time
	Logger                func(AuditEntry)
}

type enrollmentEntry struct {
	principal Principal
	expiresAt time.Time
}

type sessionEntry struct {
	principal Principal
	csrf      []byte
	expiresAt time.Time
}

type Server struct {
	allowedHosts       map[string]struct{}
	allowedOrigin      string
	secureCookies      bool
	sessionTTL         time.Duration
	streamPollInterval time.Duration
	heartbeatInterval  time.Duration
	streamWriteTimeout time.Duration
	streamMaxBacklog   int64
	streamBufferSize   int
	maxStreamsPerOp    int
	now                func() time.Time
	logger             func(AuditEntry)

	mu          sync.Mutex
	enrollments map[[32]byte]enrollmentEntry
	sessions    map[[32]byte]sessionEntry
	streams     map[uint64]streamSub
	nextSubID   uint64
}

func NewServer(cfg Config) (*Server, error) {
	if len(cfg.AllowedHosts) == 0 {
		return nil, ErrConfig
	}
	hosts := make(map[string]struct{}, len(cfg.AllowedHosts))
	for _, h := range cfg.AllowedHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || strings.ContainsAny(h, "/?#@ ") {
			return nil, ErrConfig
		}
		hosts[h] = struct{}{}
	}
	u, err := url.Parse(cfg.AllowedOrigin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, ErrConfig
	}
	ttl := cfg.SessionTTL
	if ttl == 0 {
		ttl = defaultSessionTTL
	}
	if ttl < 0 {
		return nil, ErrConfig
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	poll := cfg.StreamPollInterval
	if poll <= 0 {
		poll = defaultStreamPollInterval
	}
	hb := cfg.HeartbeatInterval
	if hb <= 0 {
		hb = defaultHeartbeatInterval
	}
	writeTimeout := cfg.StreamWriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = defaultStreamWriteTimeout
	}
	maxBacklog := cfg.StreamMaxBacklog
	if maxBacklog <= 0 {
		maxBacklog = defaultStreamMaxBacklog
	}
	bufSize := cfg.StreamBufferSize
	if bufSize <= 0 {
		bufSize = defaultStreamBufferSize
	}
	maxStreams := cfg.MaxStreamsPerOperator
	if maxStreams <= 0 {
		maxStreams = defaultMaxStreamsPerOp
	}
	return &Server{
		allowedHosts:       hosts,
		allowedOrigin:      u.Scheme + "://" + strings.ToLower(u.Host),
		secureCookies:      cfg.SecureCookies,
		sessionTTL:         ttl,
		streamPollInterval: poll,
		heartbeatInterval:  hb,
		streamWriteTimeout: writeTimeout,
		streamMaxBacklog:   maxBacklog,
		streamBufferSize:   bufSize,
		maxStreamsPerOp:    maxStreams,
		now:                now,
		logger:             cfg.Logger,
		enrollments:        make(map[[32]byte]enrollmentEntry),
		sessions:           make(map[[32]byte]sessionEntry),
		streams:            make(map[uint64]streamSub),
	}, nil
}

// IssueEnrollment creates a single-use, short-lived enrollment token. Only the
// SHA-256 hash is retained server-side.
func (s *Server) IssueEnrollment(p Principal, ttl time.Duration) (string, error) {
	if p.OperatorID == "" || p.Workspace == "" || !runPattern.MatchString(p.Workspace) || p.Store == nil || ttl <= 0 {
		return "", ErrConfig
	}
	raw, err := randomToken()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(raw))
	expires := s.now().Add(ttl)
	if !p.ExpiresAt.IsZero() && p.ExpiresAt.Before(expires) {
		expires = p.ExpiresAt
	}
	s.mu.Lock()
	s.enrollments[hash] = enrollmentEntry{principal: p, expiresAt: expires}
	s.mu.Unlock()
	return raw, nil
}

// RevokeOperator removes all pending enrollments and active sessions for one operator.
func (s *Server) RevokeOperator(operatorID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.enrollments {
		if e.principal.OperatorID == operatorID {
			delete(s.enrollments, k)
		}
	}
	for k, sess := range s.sessions {
		if sess.principal.OperatorID == operatorID {
			delete(s.sessions, k)
		}
	}
	s.cancelOperatorStreamsLocked(operatorID)
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serve)
}

type SessionResponse struct {
	CSRFToken string `json:"csrfToken"`
	Operator  string `json:"operator"`
	Workspace string `json:"workspace"`
	ExpiresAt string `json:"expiresAt"`
}

type SnapshotItemResponse struct {
	Operation    string `json:"operation"`
	Version      int    `json:"version"`
	State        string `json:"state"`
	Disposition  string `json:"disposition,omitempty"`
	Task         string `json:"task"`
	Slot         string `json:"slot"`
	ExpiresAt    string `json:"expiresAt"`
	ActivePolicy int64  `json:"activePolicy"`
}

type RunSnapshotResponse struct {
	Run            string                 `json:"run"`
	Workspace      string                 `json:"workspace"`
	Stream         string                 `json:"stream"`
	Watermark      int64                  `json:"watermark"`
	TotalCount     int64                  `json:"totalCount"`
	Limit          int                    `json:"limit"`
	Complete       bool                   `json:"complete"`
	SessionExpires string                 `json:"sessionExpires"`
	Items          []SnapshotItemResponse `json:"items"`
}

type snapshotTruncatedResponse struct {
	Error      string `json:"error"`
	TotalCount int64  `json:"totalCount"`
	Limit      int    `json:"limit"`
	Complete   bool   `json:"complete"`
}

type OperationDetailResponse struct {
	Operation      string              `json:"operation"`
	Version        int                 `json:"version"`
	State          string              `json:"state"`
	Disposition    string              `json:"disposition,omitempty"`
	SessionExpires string              `json:"sessionExpires"`
	TaskExpires    string              `json:"taskExpires"`
	ActivePolicy   int64               `json:"activePolicy"`
	Enrollment     proposal.Enrollment `json:"enrollment"`
	Ticket         string              `json:"ticket"`
	Visibility     string              `json:"visibility"`
	Body           string              `json:"body"`
	BodyQuoted     string              `json:"bodyQuoted"`
	BodyBytes      int                 `json:"bodyBytes"`
}

type DecisionResponse struct {
	Operation string `json:"operation"`
	Version   int    `json:"version"`
	State     string `json:"state"`
}

type AcknowledgementResponse struct {
	Operation   string `json:"operation"`
	Version     int    `json:"version"`
	State       string `json:"state"`
	Disposition string `json:"disposition"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type sessionRequest struct {
	Token string `json:"token"`
}

type decisionRequest struct {
	Action string `json:"action"`
}

type ackRequest struct{}

type auditWriter struct {
	w       http.ResponseWriter
	route   string
	status  int
	code    string
	version int
}

func (a *auditWriter) fail(status int, code string) {
	a.status = status
	a.code = code
	writeJSON(a.w, status, errorResponse{Error: code})
}

func (a *auditWriter) ok(status int, code string, version int, body any) {
	a.status = status
	a.code = code
	a.version = version
	writeJSON(a.w, status, body)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	start := s.now()
	reqID := newRequestID()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Request-Id", reqID)
	aw := &auditWriter{w: w, route: "unknown"}
	defer func() {
		if s.logger != nil {
			s.logger(AuditEntry{
				RequestID:  reqID,
				Method:     r.Method,
				Route:      aw.route,
				Status:     aw.status,
				Code:       aw.code,
				Version:    aw.version,
				DurationMS: s.now().Sub(start).Milliseconds(),
			})
		}
	}()

	if r.URL.RawQuery != "" || r.URL.RawPath != "" {
		aw.fail(http.StatusBadRequest, "invalid_request")
		return
	}
	if _, ok := s.allowedHosts[strings.ToLower(r.Host)]; !ok {
		aw.fail(http.StatusBadRequest, "invalid_host")
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
		aw.fail(http.StatusNotFound, "not_found")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	switch {
	case len(parts) == 1 && parts[0] == "session":
		aw.route = "/api/v1/session"
		switch r.Method {
		case http.MethodPost:
			s.handleCreateSession(aw, r)
		case http.MethodDelete:
			s.handleDeleteSession(aw, r)
		default:
			w.Header().Set("Allow", "POST, DELETE")
			aw.fail(http.StatusMethodNotAllowed, "method_not_allowed")
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "snapshot":
		aw.route = "/api/v1/runs/{run}/snapshot"
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			aw.fail(http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		s.handleSnapshot(aw, r, parts[1])
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "events":
		aw.route = "/api/v1/runs/{run}/events"
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			aw.fail(http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		s.handleEvents(aw, r, parts[1])
	case len(parts) == 2 && parts[0] == "operations":
		aw.route = "/api/v1/operations/{handle}"
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			aw.fail(http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		s.handleGetOperation(aw, r, parts[1])
	case len(parts) == 3 && parts[0] == "operations" && parts[2] == "decision":
		aw.route = "/api/v1/operations/{handle}/decision"
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			aw.fail(http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		s.handleDecision(aw, r, parts[1])
	case len(parts) == 3 && parts[0] == "operations" && parts[2] == "acknowledgement":
		aw.route = "/api/v1/operations/{handle}/acknowledgement"
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			aw.fail(http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		s.handleAcknowledge(aw, r, parts[1])
	default:
		aw.fail(http.StatusNotFound, "not_found")
	}
}

func (s *Server) checkOrigin(r *http.Request, required bool) bool {
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return !required
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return false
	}
	normalized := u.Scheme + "://" + strings.ToLower(u.Host)
	return subtle.ConstantTimeCompare([]byte(normalized), []byte(s.allowedOrigin)) == 1
}

func (s *Server) handleCreateSession(aw *auditWriter, r *http.Request) {
	if !s.checkOrigin(r, true) {
		aw.fail(http.StatusForbidden, "invalid_origin")
		return
	}
	req, status, code := decodeJSON[sessionRequest](aw.w, r)
	if code != "" {
		aw.fail(status, code)
		return
	}
	if req.Token == "" || len(req.Token) > 256 {
		aw.fail(http.StatusBadRequest, "invalid_request")
		return
	}
	hash := sha256.Sum256([]byte(req.Token))
	now := s.now()
	// Atomically remove the enrollment token so concurrent or repeated exchanges
	// cannot succeed even if downstream validation fails.
	s.mu.Lock()
	entry, ok := s.enrollments[hash]
	if ok {
		delete(s.enrollments, hash)
	}
	s.mu.Unlock()
	if !ok || !now.Before(entry.expiresAt) {
		aw.fail(http.StatusUnauthorized, "unauthorized")
		return
	}
	dbExpires, err := entry.principal.Store.Active(r.Context(), entry.principal.Workspace)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			aw.fail(http.StatusUnauthorized, "unauthorized")
			return
		}
		aw.fail(http.StatusServiceUnavailable, "store_error")
		return
	}
	expires := now.Add(s.sessionTTL)
	if !entry.principal.ExpiresAt.IsZero() && entry.principal.ExpiresAt.Before(expires) {
		expires = entry.principal.ExpiresAt
	}
	if dbExpires.Before(expires) {
		expires = dbExpires
	}
	if !now.Before(expires) {
		aw.fail(http.StatusUnauthorized, "unauthorized")
		return
	}
	rawSession, err := randomToken()
	if err != nil {
		aw.fail(http.StatusInternalServerError, "store_error")
		return
	}
	rawCSRF, err := randomToken()
	if err != nil {
		aw.fail(http.StatusInternalServerError, "store_error")
		return
	}
	sessHash := sha256.Sum256([]byte(rawSession))
	s.mu.Lock()
	s.sessions[sessHash] = sessionEntry{
		principal: entry.principal,
		csrf:      []byte(rawCSRF),
		expiresAt: expires,
	}
	s.mu.Unlock()
	s.setSessionCookie(aw.w, r, rawSession, max(1, int(expires.Sub(now).Seconds())))
	aw.ok(http.StatusCreated, "created", 0, SessionResponse{
		CSRFToken: rawCSRF,
		Operator:  entry.principal.OperatorID,
		Workspace: entry.principal.Workspace,
		ExpiresAt: expires.UTC().Format(time.RFC3339),
	})
}

func (s *Server) authenticate(r *http.Request) ([32]byte, sessionEntry, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" || len(cookie.Value) > 256 {
		return [32]byte{}, sessionEntry{}, false
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[hash]
	if !ok {
		return [32]byte{}, sessionEntry{}, false
	}
	if !now.Before(sess.expiresAt) {
		delete(s.sessions, hash)
		return [32]byte{}, sessionEntry{}, false
	}
	return hash, sess, true
}

func (s *Server) deleteSession(hash [32]byte) {
	s.mu.Lock()
	delete(s.sessions, hash)
	s.cancelSessionStreamsLocked(hash)
	s.mu.Unlock()
}

func (s *Server) checkCSRF(r *http.Request, sess sessionEntry) bool {
	got := r.Header.Get(csrfHeaderName)
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), sess.csrf) == 1
}

func (s *Server) handleDeleteSession(aw *auditWriter, r *http.Request) {
	if !s.checkOrigin(r, true) {
		aw.fail(http.StatusForbidden, "invalid_origin")
		return
	}
	hash, sess, ok := s.authenticate(r)
	if !ok {
		aw.fail(http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.checkCSRF(r, sess) {
		aw.fail(http.StatusForbidden, "invalid_csrf")
		return
	}
	s.deleteSession(hash)
	s.clearSessionCookie(aw.w, r)
	aw.status = http.StatusNoContent
	aw.code = "signed_out"
	aw.w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSnapshot(aw *auditWriter, r *http.Request, run string) {
	if !s.checkOrigin(r, false) {
		aw.fail(http.StatusForbidden, "invalid_origin")
		return
	}
	hash, sess, ok := s.authenticate(r)
	if !ok {
		aw.fail(http.StatusUnauthorized, "unauthorized")
		return
	}
	if !runPattern.MatchString(run) {
		aw.fail(http.StatusBadRequest, "invalid_request")
		return
	}
	snap, err := sess.principal.Store.Snapshot(r.Context(), sess.principal.Workspace, run, maxSnapshotItems)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			s.deleteSession(hash)
			s.clearSessionCookie(aw.w, r)
			aw.fail(http.StatusUnauthorized, "unauthorized")
			return
		}
		aw.fail(http.StatusServiceUnavailable, "store_error")
		return
	}
	if snap.Truncated || !snap.Complete || snap.TotalCount > int64(len(snap.Items)) {
		// Fail closed without emitting a stream watermark so callers cannot treat
		// an incomplete queue as complete or advance a future SSE cursor past omitted items.
		aw.status = http.StatusConflict
		aw.code = "snapshot_truncated"
		limit := snap.Limit
		if limit <= 0 {
			limit = maxSnapshotItems
		}
		writeJSON(aw.w, http.StatusConflict, snapshotTruncatedResponse{
			Error:      "snapshot_truncated",
			TotalCount: snap.TotalCount,
			Limit:      limit,
			Complete:   false,
		})
		return
	}
	items := make([]SnapshotItemResponse, 0, len(snap.Items))
	for _, it := range snap.Items {
		items = append(items, SnapshotItemResponse{
			Operation:    it.Operation,
			Version:      it.Version,
			State:        it.State,
			Disposition:  it.Disposition,
			Task:         it.Task,
			Slot:         it.Slot,
			ExpiresAt:    it.ExpiresAt.UTC().Format(time.RFC3339),
			ActivePolicy: it.ActivePolicy,
		})
	}
	limit := snap.Limit
	if limit <= 0 {
		limit = maxSnapshotItems
	}
	aw.ok(http.StatusOK, "ok", 0, RunSnapshotResponse{
		Run:            run,
		Workspace:      sess.principal.Workspace,
		Stream:         snap.Stream,
		Watermark:      snap.Watermark,
		TotalCount:     snap.TotalCount,
		Limit:          limit,
		Complete:       true,
		SessionExpires: snap.SessionExpires.UTC().Format(time.RFC3339),
		Items:          items,
	})
}

func (s *Server) loadCard(aw *auditWriter, r *http.Request, hash [32]byte, sess sessionEntry, handle string) (proposal.ReviewCard, bool) {
	if !handlePattern.MatchString(handle) {
		if _, err := sess.principal.Store.Active(r.Context(), sess.principal.Workspace); err != nil {
			if errors.Is(err, ErrUnavailable) {
				s.deleteSession(hash)
				s.clearSessionCookie(aw.w, r)
				aw.fail(http.StatusUnauthorized, "unauthorized")
				return proposal.ReviewCard{}, false
			}
			aw.fail(http.StatusServiceUnavailable, "store_error")
			return proposal.ReviewCard{}, false
		}
		aw.fail(http.StatusNotFound, "unavailable")
		return proposal.ReviewCard{}, false
	}
	card, err := sess.principal.Store.Review(r.Context(), sess.principal.Workspace, handle)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			if _, actErr := sess.principal.Store.Active(r.Context(), sess.principal.Workspace); actErr != nil {
				if errors.Is(actErr, ErrUnavailable) {
					s.deleteSession(hash)
					s.clearSessionCookie(aw.w, r)
					aw.fail(http.StatusUnauthorized, "unauthorized")
					return proposal.ReviewCard{}, false
				}
				aw.fail(http.StatusServiceUnavailable, "store_error")
				return proposal.ReviewCard{}, false
			}
			aw.fail(http.StatusNotFound, "unavailable")
			return proposal.ReviewCard{}, false
		}
		aw.fail(http.StatusServiceUnavailable, "store_error")
		return proposal.ReviewCard{}, false
	}
	if card.Enrollment.Workspace != sess.principal.Workspace {
		aw.fail(http.StatusNotFound, "unavailable")
		return proposal.ReviewCard{}, false
	}
	return card, true
}

func (s *Server) handleGetOperation(aw *auditWriter, r *http.Request, handle string) {
	if !s.checkOrigin(r, false) {
		aw.fail(http.StatusForbidden, "invalid_origin")
		return
	}
	hash, sess, ok := s.authenticate(r)
	if !ok {
		aw.fail(http.StatusUnauthorized, "unauthorized")
		return
	}
	card, ok := s.loadCard(aw, r, hash, sess, handle)
	if !ok {
		return
	}
	aw.w.Header().Set("ETag", formatETag(card.Version))
	aw.ok(http.StatusOK, "ok", card.Version, OperationDetailResponse{
		Operation:      handle,
		Version:        card.Version,
		State:          card.State,
		Disposition:    card.Disposition,
		SessionExpires: card.Session.UTC().Format(time.RFC3339),
		TaskExpires:    card.Expires.UTC().Format(time.RFC3339),
		ActivePolicy:   card.Epoch,
		Enrollment:     card.Enrollment,
		Ticket:         card.Note.Ticket,
		Visibility:     card.Note.Visibility,
		Body:           card.Note.Body,
		BodyQuoted:     strconv.QuoteToASCII(card.Note.Body),
		BodyBytes:      len(card.Note.Body),
	})
}

func (s *Server) handleDecision(aw *auditWriter, r *http.Request, handle string) {
	if !s.checkOrigin(r, true) {
		aw.fail(http.StatusForbidden, "invalid_origin")
		return
	}
	hash, sess, ok := s.authenticate(r)
	if !ok {
		aw.fail(http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.checkCSRF(r, sess) {
		aw.fail(http.StatusForbidden, "invalid_csrf")
		return
	}
	version, status, code := parseIfMatch(r.Header.Get("If-Match"))
	if code != "" {
		aw.fail(status, code)
		return
	}
	req, status, code := decodeJSON[decisionRequest](aw.w, r)
	if code != "" {
		aw.fail(status, code)
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		aw.fail(http.StatusBadRequest, "invalid_request")
		return
	}
	// Resolve existence/workspace visibility before calling decide so foreign
	// and nonexistent handles return identical 404 responses even for stale ETags.
	if _, ok := s.loadCard(aw, r, hash, sess, handle); !ok {
		return
	}
	result, err := sess.principal.Store.Decide(r.Context(), sess.principal.Workspace, handle, version, req.Action)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			aw.fail(http.StatusNotFound, "unavailable")
			return
		}
		aw.fail(http.StatusServiceUnavailable, "store_error")
		return
	}
	switch result {
	case "APPROVED", "DENIED":
		next := version + 1
		aw.w.Header().Set("ETag", formatETag(next))
		aw.ok(http.StatusOK, result, next, DecisionResponse{Operation: handle, Version: next, State: result})
	case "STALE":
		aw.fail(http.StatusPreconditionFailed, "stale")
	case "EXPIRED":
		aw.fail(http.StatusConflict, "expired")
	case "OUT_OF_SCOPE":
		aw.fail(http.StatusForbidden, "out_of_scope")
	case "UNAVAILABLE":
		if _, actErr := sess.principal.Store.Active(r.Context(), sess.principal.Workspace); errors.Is(actErr, ErrUnavailable) {
			s.deleteSession(hash)
			s.clearSessionCookie(aw.w, r)
			aw.fail(http.StatusUnauthorized, "unauthorized")
			return
		}
		aw.fail(http.StatusNotFound, "unavailable")
	default:
		aw.fail(http.StatusServiceUnavailable, "store_error")
	}
}

func (s *Server) handleAcknowledge(aw *auditWriter, r *http.Request, handle string) {
	if !s.checkOrigin(r, true) {
		aw.fail(http.StatusForbidden, "invalid_origin")
		return
	}
	hash, sess, ok := s.authenticate(r)
	if !ok {
		aw.fail(http.StatusUnauthorized, "unauthorized")
		return
	}
	if !s.checkCSRF(r, sess) {
		aw.fail(http.StatusForbidden, "invalid_csrf")
		return
	}
	version, status, code := parseIfMatch(r.Header.Get("If-Match"))
	if code != "" {
		aw.fail(status, code)
		return
	}
	if _, status, code := decodeJSON[ackRequest](aw.w, r); code != "" {
		aw.fail(status, code)
		return
	}
	if _, ok := s.loadCard(aw, r, hash, sess, handle); !ok {
		return
	}
	result, err := sess.principal.Store.Acknowledge(r.Context(), sess.principal.Workspace, handle, version)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			aw.fail(http.StatusNotFound, "unavailable")
			return
		}
		aw.fail(http.StatusServiceUnavailable, "store_error")
		return
	}
	switch result {
	case "ACKNOWLEDGED":
		next := version + 1
		aw.w.Header().Set("ETag", formatETag(next))
		aw.ok(http.StatusOK, "acknowledged", next, AcknowledgementResponse{
			Operation: handle, Version: next, State: "UNKNOWN", Disposition: "acknowledged",
		})
	case "STALE":
		aw.fail(http.StatusPreconditionFailed, "stale")
	case "UNAVAILABLE":
		if _, actErr := sess.principal.Store.Active(r.Context(), sess.principal.Workspace); errors.Is(actErr, ErrUnavailable) {
			s.deleteSession(hash)
			s.clearSessionCookie(aw.w, r)
			aw.fail(http.StatusUnauthorized, "unauthorized")
			return
		}
		aw.fail(http.StatusNotFound, "unavailable")
	default:
		aw.fail(http.StatusServiceUnavailable, "store_error")
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/api/v1",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.secureCookies || r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/api/v1",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.secureCookies || r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

func decodeJSON[T any](w http.ResponseWriter, r *http.Request) (T, int, string) {
	var zero T
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return zero, http.StatusUnsupportedMediaType, "unsupported_media_type"
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return zero, http.StatusRequestEntityTooLarge, "request_too_large"
		}
		return zero, http.StatusBadRequest, "invalid_request"
	}
	v, err := strictjson.Decode[T](bytes.NewReader(raw))
	if err != nil {
		return zero, http.StatusBadRequest, "invalid_request"
	}
	return v, 0, ""
}

func parseIfMatch(header string) (int, int, string) {
	if header == "" {
		return 0, http.StatusPreconditionRequired, "precondition_required"
	}
	m := etagPattern.FindStringSubmatch(header)
	if len(m) != 2 {
		return 0, http.StatusBadRequest, "invalid_precondition"
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0, http.StatusBadRequest, "invalid_precondition"
	}
	return n, 0, ""
}

func formatETag(version int) string {
	return `"` + strconv.Itoa(version) + `"`
}

func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func newRequestID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "000000000000000000000000"
	}
	return hex.EncodeToString(b[:])
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
