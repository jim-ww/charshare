// Package nostrtest has relays for tests, which store events in memory.
package nostrtest

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"

	"charshare/core/jsonx"
	"charshare/core/nostr"
)

// Network holds relays by their normalized URL.
type Network map[string]*Relay

func (n Network) Dial(_ context.Context, url string) (nostr.Conn, error) {
	r := n[url]
	if r == nil {
		return nil, errors.New("no such host")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.down {
		return nil, errors.New("connection refused")
	}
	c := &conn{incoming: make(chan []byte, 1000), closed: make(chan struct{})}
	c.session = r.connect(func(message []byte) { c.incoming <- message })
	r.conns = append(r.conns, c)
	return c, nil
}

// Relay is a NIP-01 relay.
type Relay struct {
	mu       sync.Mutex
	events   []nostr.Event
	received []nostr.Event
	sessions map[*Session]bool
	conns    []*conn
	down     bool
	refuse   string

	// CantCount makes the relay ignore COUNT messages.
	CantCount bool
}

// SetDown closes all connections and refuses new ones.
func (r *Relay) SetDown(down bool) {
	r.mu.Lock()
	conns := r.conns
	r.down, r.conns = down, nil
	r.mu.Unlock()
	if down {
		for _, c := range conns {
			c.Close()
		}
	}
}

// Refuse makes the relay reject new events with a message, or accept them
// again if it's empty.
func (r *Relay) Refuse(message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refuse = message
}

// Events returns what the relay has stored.
func (r *Relay) Events() []nostr.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

// Received returns every event that clients sent, even if not stored.
func (r *Relay) Received() []nostr.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.received)
}

// Store adds an event as if a client had sent it.
func (r *Relay) Store(e nostr.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.store(e)
}

func (r *Relay) store(e nostr.Event) {
	if e.Kind == 5 {
		r.events = slices.DeleteFunc(r.events, func(old nostr.Event) bool {
			return old.PubKey == e.PubKey && slices.ContainsFunc(e.Tags, func(tag nostr.Tag) bool {
				return len(tag) > 1 && (tag[0] == "e" && tag[1] == old.ID ||
					tag[0] == "a" && tag[1] == old.Address() && old.CreatedAt <= e.CreatedAt)
			})
		})
	}
	if address := e.Address(); address != "" {
		if i := slices.IndexFunc(r.events, func(old nostr.Event) bool { return old.Address() == address }); i >= 0 {
			if !e.Newer(r.events[i]) {
				return
			}
			r.events = slices.Delete(r.events, i, i+1)
		}
	}
	r.events = append(r.events, e)
	for s := range r.sessions {
		for id, filters := range s.subscriptions {
			if matches(filters, e) {
				s.send("EVENT", id, e)
			}
		}
	}
}

func matches(filters []nostr.Filter, e nostr.Event) bool {
	return slices.ContainsFunc(filters, func(f nostr.Filter) bool { return f.Matches(e) })
}

// Session is one client's connection.
type Session struct {
	relay         *Relay
	write         func([]byte)
	subscriptions map[string][]nostr.Filter
}

// Connect starts a session. write must not block or call the session.
func (r *Relay) Connect(write func([]byte)) *Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.connect(write)
}

func (r *Relay) connect(write func([]byte)) *Session {
	s := &Session{relay: r, write: write, subscriptions: map[string][]nostr.Filter{}}
	if r.sessions == nil {
		r.sessions = map[*Session]bool{}
	}
	r.sessions[s] = true
	return s
}

func (s *Session) Close() {
	s.relay.mu.Lock()
	defer s.relay.mu.Unlock()
	delete(s.relay.sessions, s)
}

func (s *Session) send(message ...any) {
	if data, err := jsonx.Marshal(message); err == nil {
		s.write(data)
	}
}

func parseFilter(raw jsontext.Value) (nostr.Filter, error) {
	var fields map[string]jsontext.Value
	if err := jsonx.Unmarshal(raw, &fields); err != nil {
		return nostr.Filter{}, err
	}
	f := nostr.Filter{Tags: map[string][]string{}}
	known := map[string]any{"ids": &f.IDs, "authors": &f.Authors, "kinds": &f.Kinds, "since": &f.Since, "until": &f.Until, "limit": &f.Limit}
	for name, value := range fields {
		var err error
		if tag, ok := strings.CutPrefix(name, "#"); ok {
			var values []string
			err = jsonx.Unmarshal(value, &values)
			f.Tags[tag] = values
		} else if field, ok := known[name]; ok {
			err = jsonx.Unmarshal(value, field)
		} else {
			err = errors.New("unknown filter " + name)
		}
		if err != nil {
			return f, err
		}
	}
	return f, nil
}

// Handle processes a client message.
func (s *Session) Handle(data []byte) {
	r := s.relay
	r.mu.Lock()
	defer r.mu.Unlock()
	var parts []jsontext.Value
	var kind, id string
	if jsonx.Unmarshal(data, &parts) != nil || len(parts) < 2 || jsonx.Unmarshal(parts[0], &kind) != nil {
		s.send("NOTICE", "error: invalid message")
		return
	}
	switch kind {
	case "EVENT":
		var e nostr.Event
		if jsonx.Unmarshal(parts[1], &e) != nil || !e.Verify() {
			s.send("OK", e.ID, false, "invalid: bad event")
			return
		}
		r.received = append(r.received, e)
		if r.refuse != "" {
			s.send("OK", e.ID, false, r.refuse)
			return
		}
		r.store(e)
		s.send("OK", e.ID, true, "")
	case "REQ", "COUNT":
		var filters []nostr.Filter
		for _, raw := range parts[2:] {
			f, err := parseFilter(raw)
			if err != nil {
				s.send("NOTICE", "error: "+err.Error())
				return
			}
			filters = append(filters, f)
		}
		jsonx.Unmarshal(parts[1], &id)
		found := r.find(filters)
		if kind == "COUNT" {
			if r.CantCount {
				s.send("NOTICE", "unknown message COUNT")
				return
			}
			s.send("COUNT", id, map[string]int{"count": len(found)})
			return
		}
		for _, e := range found {
			s.send("EVENT", id, e)
		}
		s.send("EOSE", id)
		s.subscriptions[id] = filters
	case "CLOSE":
		jsonx.Unmarshal(parts[1], &id)
		delete(s.subscriptions, id)
	}
}

// find returns the newest events first, as NIP-01 says.
func (r *Relay) find(filters []nostr.Filter) []nostr.Event {
	found := map[string]nostr.Event{}
	for _, f := range filters {
		sorted := slices.SortedFunc(slices.Values(r.events), func(a, b nostr.Event) int {
			if a.Newer(b) {
				return -1
			}
			return 1
		})
		n := 0
		for _, e := range sorted {
			if f.Matches(e) && (f.Limit == 0 || n < f.Limit) {
				found[e.ID] = e
				n++
			}
		}
	}
	return slices.SortedFunc(maps.Values(found), func(a, b nostr.Event) int {
		if a.Newer(b) {
			return -1
		}
		return 1
	})
}

type conn struct {
	session  *Session
	incoming chan []byte
	once     sync.Once
	closed   chan struct{}
}

func (c *conn) Read() ([]byte, error) {
	select {
	case data := <-c.incoming:
		return data, nil
	case <-c.closed:
		return nil, io.EOF
	}
}

func (c *conn) Write(_ context.Context, data []byte) error {
	select {
	case <-c.closed:
		return io.ErrClosedPipe
	default:
		c.session.Handle(data)
		return nil
	}
}

func (c *conn) Close() error {
	c.once.Do(func() {
		close(c.closed)
		c.session.Close()
	})
	return nil
}
