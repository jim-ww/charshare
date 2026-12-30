package nostr

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"charshare/core/jsonx"
)

const (
	connectTimeout = 5 * time.Second
	writeTimeout   = 5 * time.Second
	// silenceTimeout is how long a relay may take to answer a query with
	// anything before it counts as unreachable.
	silenceTimeout = 5 * time.Second
	// failureBackoff is how long a relay that couldn't be reached is skipped.
	failureBackoff = 30 * time.Second
	maxRateLimit   = 5 * time.Minute
)

var (
	errRecentlyFailed = errors.New("relay was unreachable a moment ago")
	errDisconnected   = errors.New("relay disconnected")
)

// Conn is one WebSocket connection carrying text messages. Close must unblock
// Read. All methods may be called at the same time.
type Conn interface {
	Read() ([]byte, error)
	Write(context.Context, []byte) error
	Close() error
}

type Dial func(ctx context.Context, url string) (Conn, error)

// ClosedError is a relay's reason for refusing a subscription or event.
type ClosedError struct{ Message string }

func (e *ClosedError) Error() string { return "refused by relay: " + e.Message }

// Prefix is the machine-readable part, such as "rate-limited".
func (e *ClosedError) Prefix() string {
	prefix, _, _ := strings.Cut(e.Message, ":")
	return prefix
}

// relay owns the single connection NIP-01 asks clients to share.
type relay struct {
	url  string
	dial Dial

	mu       sync.Mutex
	link     *link
	dialing  *dialing
	failedAt time.Time
	// limited holds when each message type may be sent again.
	limited map[string]time.Time
	// cantCount is whether the relay has ignored or refused a COUNT.
	cantCount bool
}

type dialing struct {
	done chan struct{}
	link *link
	err  error
}

// link is one live connection.
type link struct {
	relay *relay
	conn  Conn
	done  chan struct{} // closed on disconnect
	heard atomic.Int64  // messages from the relay

	mu     sync.Mutex
	closed bool
	nextID int
	subs   map[string]*subscription
	acks   map[string][]chan error // by event ID
	counts map[string]chan int     // by query ID, closed if refused
}

type subscription struct {
	id     string
	link   *link
	filter Filter
	event  func(Event)
	stored chan struct{} // closed on EOSE
	eose   bool
	ended  chan error // receives the relay's reason, if it ends it
}

func newRelay(url string, dial Dial) *relay {
	return &relay{url: url, dial: dial, limited: map[string]time.Time{}}
}

func (r *relay) recentlyFailed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.failedAt.IsZero() && time.Since(r.failedAt) < failureBackoff
}

// connect returns the live connection, opening one if needed. Concurrent
// callers share one attempt, which outlives any of them giving up.
func (r *relay) connect(ctx context.Context, force bool) (*link, error) {
	r.mu.Lock()
	if !force && r.dialing == nil && !r.failedAt.IsZero() && time.Since(r.failedAt) < failureBackoff {
		r.mu.Unlock()
		return nil, errRecentlyFailed
	}
	if r.link != nil && r.link.alive() {
		defer r.mu.Unlock()
		return r.link, nil
	}
	if r.dialing == nil {
		r.dialing = &dialing{done: make(chan struct{})}
		go r.open(r.dialing)
	}
	attempt := r.dialing
	r.mu.Unlock()
	select {
	case <-attempt.done:
		return attempt.link, attempt.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *relay) open(attempt *dialing) {
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()
	conn, err := r.dial(ctx, r.url)
	r.mu.Lock()
	abandoned := r.dialing != attempt
	switch {
	case abandoned:
		if err == nil {
			conn.Close()
		}
		attempt.err = errDisconnected
	case err != nil:
		attempt.err = err
		r.failedAt = time.Now()
	default:
		r.failedAt = time.Time{}
		attempt.link = &link{relay: r, conn: conn, done: make(chan struct{}), subs: map[string]*subscription{}, acks: map[string][]chan error{}, counts: map[string]chan int{}}
		r.link = attempt.link
		go attempt.link.read()
	}
	if !abandoned {
		r.dialing = nil
	}
	r.mu.Unlock()
	close(attempt.done)
}

func (r *relay) setFailed(failed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failedAt = time.Time{}
	if failed {
		r.failedAt = time.Now()
	}
}

func (r *relay) disconnect() {
	r.mu.Lock()
	l := r.link
	r.dialing = nil // open() discards its result
	r.failedAt = time.Time{}
	r.mu.Unlock()
	if l != nil {
		l.close()
	}
}

// waitForLimit honors a delay the relay asked for.
func (r *relay) waitForLimit(ctx context.Context, messageType string) error {
	r.mu.Lock()
	delay := time.Until(r.limited[messageType])
	r.mu.Unlock()
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return &ClosedError{Message: "rate-limited: try again later"}
	}
}

func (r *relay) noteLimit(messageType, message, milliseconds string) {
	if (&ClosedError{Message: message}).Prefix() != "rate-limited" {
		return
	}
	ms, err := strconv.ParseUint(milliseconds, 10, 32)
	if err != nil || ms == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.limited[messageType] = time.Now().Add(min(time.Duration(ms)*time.Millisecond, maxRateLimit))
}

func (l *link) alive() bool {
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}

func (l *link) close() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	close(l.done)
	l.mu.Unlock()
	l.conn.Close()
	l.relay.mu.Lock()
	if l.relay.link == l {
		l.relay.link = nil
	}
	l.relay.mu.Unlock()
}

func (l *link) send(message ...any) error {
	data, err := jsonx.Marshal(message)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	if err := l.conn.Write(ctx, data); err != nil {
		l.close()
		return fmt.Errorf("%w: %w", errDisconnected, err)
	}
	return nil
}

func (l *link) subscribe(ctx context.Context, filter Filter, event func(Event)) (*subscription, error) {
	if err := l.relay.waitForLimit(ctx, "REQ"); err != nil {
		return nil, err
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, errDisconnected
	}
	l.nextID++
	s := &subscription{
		id: strconv.Itoa(l.nextID), link: l, filter: filter, event: event,
		stored: make(chan struct{}), ended: make(chan error, 1),
	}
	l.subs[s.id] = s
	l.mu.Unlock()
	if err := l.send("REQ", s.id, filter); err != nil {
		return nil, err
	}
	return s, nil
}

// close ends the subscription, telling the relay unless it ended it itself.
func (s *subscription) close() {
	s.link.mu.Lock()
	_, open := s.link.subs[s.id]
	delete(s.link.subs, s.id)
	open = open && !s.link.closed
	s.link.mu.Unlock()
	if open {
		s.link.send("CLOSE", s.id)
	}
}

// publish sends an event and waits for the relay to accept it.
func (l *link) publish(ctx context.Context, e Event) error {
	if err := l.relay.waitForLimit(ctx, "EVENT"); err != nil {
		return err
	}
	ack := make(chan error, 1)
	l.mu.Lock()
	l.acks[e.ID] = append(l.acks[e.ID], ack)
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.acks[e.ID] = slices.DeleteFunc(l.acks[e.ID], func(other chan error) bool { return other == ack })
		if len(l.acks[e.ID]) == 0 {
			delete(l.acks, e.ID)
		}
	}()
	if err := l.send("EVENT", e); err != nil {
		return err
	}
	select {
	case err := <-ack:
		return err
	case <-l.done:
		return errDisconnected
	case <-ctx.Done():
		return ctx.Err()
	}
}

// count asks how many events match (NIP-45). Relays that don't support it may
// not answer.
func (l *link) count(ctx context.Context, filter Filter) (int, error) {
	if err := l.relay.waitForLimit(ctx, "REQ"); err != nil {
		return 0, err
	}
	answer := make(chan int, 1)
	l.mu.Lock()
	l.nextID++
	id := strconv.Itoa(l.nextID)
	l.counts[id] = answer
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.counts, id)
	}()
	if err := l.send("COUNT", id, filter); err != nil {
		return 0, err
	}
	select {
	case n, ok := <-answer:
		if !ok {
			return 0, errCantCount
		}
		return n, nil
	case <-l.done:
		return 0, errDisconnected
	case <-ctx.Done():
		return 0, errCantCount
	}
}

func (l *link) read() {
	defer l.close()
	for {
		data, err := l.conn.Read()
		if err != nil {
			return
		}
		l.heard.Add(1)
		l.relay.setFailed(false)
		l.handle(data)
	}
}

// handle processes one relay message. Anything malformed is ignored.
func (l *link) handle(data []byte) {
	var parts []jsontext.Value
	if jsonx.Unmarshal(data, &parts) != nil || len(parts) < 2 {
		return
	}
	text := func(i int) string {
		var s string
		if i < len(parts) && parts[i].Kind() == '"' {
			jsonx.Unmarshal(parts[i], &s)
		}
		return s
	}
	switch text(0) {
	case "EVENT":
		l.mu.Lock()
		s := l.subs[text(1)]
		l.mu.Unlock()
		var e Event
		if s == nil || len(parts) < 3 || jsonx.Unmarshal(parts[2], &e) != nil || !s.filter.Matches(e) {
			return
		}
		s.event(e)
	case "EOSE":
		l.mu.Lock()
		if s := l.subs[text(1)]; s != nil && !s.eose {
			s.eose = true
			close(s.stored)
		}
		l.mu.Unlock()
	case "CLOSED":
		l.relay.noteLimit("REQ", text(2), text(3))
		l.mu.Lock()
		if s := l.subs[text(1)]; s != nil {
			delete(l.subs, s.id)
			s.ended <- &ClosedError{Message: text(2)}
		}
		if answer := l.counts[text(1)]; answer != nil {
			delete(l.counts, text(1))
			close(answer)
		}
		l.mu.Unlock()
	case "COUNT":
		var result struct {
			Count *int `json:"count"`
		}
		if len(parts) < 3 || jsonx.Unmarshal(parts[2], &result) != nil || result.Count == nil || *result.Count < 0 {
			return
		}
		l.mu.Lock()
		if answer := l.counts[text(1)]; answer != nil {
			delete(l.counts, text(1))
			answer <- *result.Count
		}
		l.mu.Unlock()
	case "OK":
		if len(parts) < 3 {
			return
		}
		var err error
		if message := text(3); parts[2].Kind() != 't' {
			l.relay.noteLimit("EVENT", message, text(4))
			// The relay already has it, which is all we wanted.
			if refusal := (&ClosedError{Message: message}); refusal.Prefix() != "duplicate" {
				err = refusal
			}
		}
		l.mu.Lock()
		acks := l.acks[text(1)]
		delete(l.acks, text(1))
		l.mu.Unlock()
		for _, ack := range acks {
			ack <- err
		}
	}
}
