package operatorapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
)

const (
	defaultStreamPollInterval = 500 * time.Millisecond
	defaultHeartbeatInterval  = 15 * time.Second
	defaultStreamWriteTimeout = 5 * time.Second
	defaultStreamMaxBacklog   = int64(64)
	defaultStreamBufferSize   = 8
	defaultMaxStreamsPerOp    = 4
	maxEventBatchSize         = 32
)

type streamSub struct {
	id         uint64
	session    [32]byte
	operatorID string
	cancel     context.CancelFunc
}

type SSEEventItem struct {
	Seq        int64  `json:"seq"`
	Operation  string `json:"operation"`
	Stage      int    `json:"stage"`
	Kind       string `json:"kind"`
	OccurredUS int64  `json:"occurredUs"`
	Window     string `json:"window"`
	Changes    int    `json:"changes"`
	Reason     string `json:"reason"`
}

type SSEBatchPayload struct {
	Stream  string         `json:"stream"`
	FromSeq int64          `json:"fromSeq"`
	ToSeq   int64          `json:"toSeq"`
	Events  []SSEEventItem `json:"events"`
}

type SSEResetPayload struct {
	Reason     string `json:"reason"`
	Stream     string `json:"stream,omitempty"`
	Watermark  int64  `json:"watermark,omitempty"`
	TotalCount int64  `json:"totalCount,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

func parseEventCursor(raw string) (stream string, seq int64, hasCursor bool, ok bool) {
	if raw == "" {
		return "", 0, false, true
	}
	parts := strings.Split(raw, ":")
	if len(parts) != 2 || !handlePattern.MatchString(parts[0]) {
		return "", 0, false, false
	}
	if parts[1] == "" || (len(parts[1]) > 1 && parts[1][0] == '0') {
		return "", 0, false, false
	}
	n, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || n < 0 {
		return "", 0, false, false
	}
	return parts[0], n, true, true
}

func formatSSE(event, id string, payload any) (string, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if id != "" {
		b.WriteString("id: ")
		b.WriteString(id)
		b.WriteByte('\n')
	}
	b.WriteString("event: ")
	b.WriteString(event)
	b.WriteString("\ndata: ")
	b.Write(data)
	b.WriteString("\n\n")
	return b.String(), nil
}

func (s *Server) registerStream(sessHash [32]byte, operatorID string, cancel context.CancelFunc) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, sub := range s.streams {
		if sub.operatorID == operatorID {
			count++
		}
	}
	if count >= s.maxStreamsPerOp {
		return 0, false
	}
	s.nextSubID++
	id := s.nextSubID
	s.streams[id] = streamSub{id: id, session: sessHash, operatorID: operatorID, cancel: cancel}
	return id, true
}

func (s *Server) unregisterStream(id uint64) {
	s.mu.Lock()
	delete(s.streams, id)
	s.mu.Unlock()
}

func (s *Server) cancelSessionStreamsLocked(sessHash [32]byte) {
	for id, sub := range s.streams {
		if sub.session == sessHash {
			sub.cancel()
			delete(s.streams, id)
		}
	}
}

func (s *Server) cancelOperatorStreamsLocked(operatorID string) {
	for id, sub := range s.streams {
		if sub.operatorID == operatorID {
			sub.cancel()
			delete(s.streams, id)
		}
	}
}

func (s *Server) handleEvents(aw *auditWriter, r *http.Request, run string) {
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
	cursorStream, cursorSeq, hasCursor, ok := parseEventCursor(r.Header.Get("Last-Event-ID"))
	if !ok {
		aw.fail(http.StatusBadRequest, "invalid_cursor")
		return
	}
	flusher, ok := aw.w.(http.Flusher)
	if !ok {
		aw.fail(http.StatusInternalServerError, "store_error")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	subID, ok := s.registerStream(hash, sess.principal.OperatorID, cancel)
	if !ok {
		aw.fail(http.StatusTooManyRequests, "too_many_streams")
		return
	}
	defer s.unregisterStream(subID)

	// Perform initial snapshot read before switching to text/event-stream so
	// revoked or unreachable stores still return proper HTTP status codes.
	readAfter := cursorSeq
	if !hasCursor {
		readAfter = 0
	}
	initial, err := sess.principal.Store.Events(ctx, sess.principal.Workspace, run, readAfter, maxEventBatchSize)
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

	aw.w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	aw.w.Header().Set("X-Accel-Buffering", "no")
	aw.w.WriteHeader(http.StatusOK)
	aw.status = http.StatusOK
	var endCode atomic.Value
	endCode.Store("stream_closed")
	setCode := func(c string) { endCode.Store(c) }
	rc := http.NewResponseController(aw.w)
	flusher.Flush()

	frames := make(chan string, s.streamBufferSize)
	done := make(chan struct{})
	enqueue := func(frame string) bool {
		select {
		case <-ctx.Done():
			return false
		case frames <- frame:
			return true
		default:
			// Slow consumer exceeded bounded buffer; drop subscriber instead of growing memory.
			setCode("slow_consumer")
			cancel()
			return false
		}
	}
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case frame, open := <-frames:
				if !open {
					return
				}
				_ = rc.SetWriteDeadline(time.Now().Add(s.streamWriteTimeout))
				if _, err := aw.w.Write([]byte(frame)); err != nil {
					setCode("write_failed")
					cancel()
					return
				}
				flusher.Flush()
			}
		}
	}()
	defer func() {
		close(frames)
		<-done
		aw.code = endCode.Load().(string)
	}()

	sendReset := func(reason, stream string, watermark, total int64, limit int) {
		setCode(reason)
		frame, err := formatSSE("reset", "", SSEResetPayload{
			Reason: reason, Stream: stream, Watermark: watermark, TotalCount: total, Limit: limit,
		})
		if err == nil {
			enqueue(frame)
		}
	}

	if initial.TotalProposals > maxSnapshotItems {
		sendReset("snapshot_truncated", "", 0, initial.TotalProposals, maxSnapshotItems)
		return
	}

	activeStream := initial.Stream
	if !hasCursor {
		frame, err := formatSSE("reset", "", SSEResetPayload{
			Reason: "initial_sync", Stream: initial.Stream, Watermark: initial.LastSeq,
		})
		if err != nil || !enqueue(frame) {
			return
		}
		cursorSeq = initial.LastSeq
	} else {
		switch {
		case initial.Stream == "" || cursorStream != initial.Stream:
			sendReset("stream_changed", initial.Stream, initial.LastSeq, 0, 0)
			return
		case cursorSeq > initial.LastSeq:
			sendReset("cursor_ahead", initial.Stream, initial.LastSeq, 0, 0)
			return
		case initial.LastSeq-cursorSeq > s.streamMaxBacklog:
			sendReset("cursor_expired", initial.Stream, initial.LastSeq, 0, 0)
			return
		}
	}

	trimAtomicBatch := func(events []proposal.ReviewEvent, expectedStart, lastSeq int64) ([]proposal.ReviewEvent, string) {
		if len(events) == 0 {
			return nil, ""
		}
		for i, e := range events {
			if e.Seq != expectedStart+int64(i) {
				return nil, "gap"
			}
		}
		isContinuation := func(kind string) bool {
			return kind == "policy.review_required" || strings.HasPrefix(kind, "verdict.") || kind == "review.required"
		}
		if isContinuation(events[0].Kind) {
			return nil, "mid_group_cursor"
		}
		hasMore := events[len(events)-1].Seq < lastSeq
		safeEnd := 0
		for i := 0; i < len(events); {
			cur := events[i]
			switch cur.Kind {
			case "proposal.created":
				if i+1 >= len(events) {
					if hasMore {
						goto done
					}
					return nil, "group_boundary_error"
				}
				next := events[i+1]
				if next.Kind != "policy.review_required" || next.Operation != cur.Operation || next.Stage != cur.Stage+1 {
					return nil, "group_boundary_error"
				}
				i += 2
				safeEnd = i
			case "readback.observed":
				if i+1 >= len(events) {
					if hasMore {
						goto done
					}
					return nil, "group_boundary_error"
				}
				verdict := events[i+1]
				if !strings.HasPrefix(verdict.Kind, "verdict.") || verdict.Operation != cur.Operation || verdict.Stage != cur.Stage+1 {
					return nil, "group_boundary_error"
				}
				if verdict.Kind == "verdict.UNKNOWN" {
					if i+2 < len(events) {
						third := events[i+2]
						if third.Kind == "review.required" {
							if third.Operation != cur.Operation || third.Stage != verdict.Stage+1 {
								return nil, "group_boundary_error"
							}
							i += 3
							safeEnd = i
							continue
						}
					} else if hasMore {
						// A full/truncated page ending on verdict.UNKNOWN cannot tell whether
						// review.required follows immediately in the next page.
						goto done
					}
				}
				i += 2
				safeEnd = i
			case "review.approved", "review.denied", "dispatch.claimed", "review.acknowledged":
				i++
				safeEnd = i
			default:
				return nil, "group_boundary_error"
			}
		}
	done:
		if safeEnd == 0 {
			return nil, "group_boundary_error"
		}
		return events[:safeEnd], ""
	}

	emitBatch := func(b proposal.ReviewEventBatch) bool {
		if len(b.Events) == 0 {
			return true
		}
		safe, resetReason := trimAtomicBatch(b.Events, cursorSeq+1, b.LastSeq)
		if resetReason != "" {
			sendReset(resetReason, b.Stream, b.LastSeq, 0, 0)
			return false
		}
		if len(safe) == 0 {
			sendReset("group_boundary_error", b.Stream, b.LastSeq, 0, 0)
			return false
		}
		items := make([]SSEEventItem, 0, len(safe))
		for _, e := range safe {
			items = append(items, SSEEventItem{
				Seq: e.Seq, Operation: e.Operation, Stage: e.Stage, Kind: e.Kind,
				OccurredUS: e.OccurredUS, Window: e.Window, Changes: e.Changes, Reason: e.Reason,
			})
		}
		fromSeq := items[0].Seq
		toSeq := items[len(items)-1].Seq
		frame, err := formatSSE("batch", fmt.Sprintf("%s:%d", b.Stream, toSeq), SSEBatchPayload{
			Stream: b.Stream, FromSeq: fromSeq, ToSeq: toSeq, Events: items,
		})
		if err != nil || !enqueue(frame) {
			return false
		}
		cursorSeq = toSeq
		return true
	}

	drain := func(first proposal.ReviewEventBatch) bool {
		cur := first
		for {
			if cur.TotalProposals > maxSnapshotItems {
				sendReset("snapshot_truncated", "", 0, cur.TotalProposals, maxSnapshotItems)
				return false
			}
			if cur.Stream != activeStream {
				if activeStream == "" && cur.Stream != "" && cursorSeq == 0 {
					activeStream = cur.Stream
				} else {
					sendReset("stream_changed", cur.Stream, cur.LastSeq, 0, 0)
					return false
				}
			}
			if cursorSeq > cur.LastSeq {
				sendReset("cursor_ahead", cur.Stream, cur.LastSeq, 0, 0)
				return false
			}
			if cur.LastSeq-cursorSeq > s.streamMaxBacklog {
				sendReset("cursor_expired", cur.Stream, cur.LastSeq, 0, 0)
				return false
			}
			if !emitBatch(cur) {
				return false
			}
			if cursorSeq >= cur.LastSeq {
				return true
			}
			if len(cur.Events) == 0 {
				sendReset("gap", cur.Stream, cur.LastSeq, 0, 0)
				return false
			}
			next, err := sess.principal.Store.Events(ctx, sess.principal.Workspace, run, cursorSeq, maxEventBatchSize)
			if err != nil {
				if errors.Is(err, ErrUnavailable) {
					s.deleteSession(hash)
					setCode("unauthorized")
				} else {
					setCode("store_error")
				}
				return false
			}
			cur = next
		}
	}

	if hasCursor {
		if !drain(initial) {
			return
		}
	}

	poll := time.NewTicker(s.streamPollInterval)
	defer poll.Stop()
	hb := time.NewTicker(s.heartbeatInterval)
	defer hb.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-hb.C:
			if !s.now().Before(sess.expiresAt) {
				s.deleteSession(hash)
				setCode("unauthorized")
				return
			}
			if !enqueue(": heartbeat\n\n") {
				return
			}
		case <-poll.C:
			if !s.now().Before(sess.expiresAt) {
				s.deleteSession(hash)
				setCode("unauthorized")
				return
			}
			b, err := sess.principal.Store.Events(ctx, sess.principal.Workspace, run, cursorSeq, maxEventBatchSize)
			if err != nil {
				if errors.Is(err, ErrUnavailable) {
					s.deleteSession(hash)
					setCode("unauthorized")
				} else {
					setCode("store_error")
				}
				return
			}
			if !drain(b) {
				return
			}
		}
	}
}
