package nostr

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"charshare/core/jsonx"
)

const relayURL = "wss://relay.example"

// fakeRelay answers each client message using reply. Tests run it in a
// synctest bubble, where time only passes when everything is waiting.
type fakeRelay struct {
	reply func(c *fakeConn, message []any)
	fail  error

	mu       sync.Mutex
	dials    int
	received []string // message types, in order
	current  *fakeConn
}

type fakeConn struct {
	relay    *fakeRelay
	incoming chan []byte
	once     sync.Once
	closed   chan struct{}
}

func (r *fakeRelay) dial(ctx context.Context, _ string) (Conn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dials++
	if r.fail != nil {
		return nil, r.fail
	}
	r.current = &fakeConn{relay: r, incoming: make(chan []byte, 100), closed: make(chan struct{})}
	return r.current, nil
}

func (r *fakeRelay) log() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.received, " ")
}

func (c *fakeConn) send(message ...any) {
	data, err := jsonx.Marshal(message)
	if err != nil {
		panic(err)
	}
	c.incoming <- data
}

func (c *fakeConn) Read() ([]byte, error) {
	select {
	case data := <-c.incoming:
		return data, nil
	case <-c.closed:
		return nil, io.EOF
	}
}

func (c *fakeConn) Write(_ context.Context, data []byte) error {
	select {
	case <-c.closed:
		return io.ErrClosedPipe
	default:
	}
	var message []any
	jsonx.Unmarshal(data, &message)
	c.relay.mu.Lock()
	c.relay.received = append(c.relay.received, message[0].(string))
	c.relay.mu.Unlock()
	c.relay.reply(c, message)
	return nil
}

func (c *fakeConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func allow() error { return nil }

// pool routes each URL to its own fake relay.
func pool(relays map[string]*fakeRelay) *Pool {
	return NewPool(func(ctx context.Context, url string) (Conn, error) { return relays[url].dial(ctx, url) }, allow, allow)
}

func note(content string) Event {
	e, err := Sign(Template{CreatedAt: 100, Kind: 1, Content: content}, secret)
	if err != nil {
		panic(err)
	}
	return e
}

var notes = Filter{Kinds: []uint16{1}}

// serving answers every REQ with the events, then EOSE.
func serving(events ...Event) *fakeRelay {
	return &fakeRelay{reply: func(c *fakeConn, m []any) {
		if m[0] == "REQ" {
			for _, e := range events {
				c.send("EVENT", m[1], e)
			}
			c.send("EOSE", m[1])
		}
	}}
}

func query(t *testing.T, p *Pool, urls ...string) ([]string, error) {
	t.Helper()
	var got []string
	_, err := p.Query(t.Context(), urls, notes, func(e Event) { got = append(got, e.Content) })
	return got, err
}

func expect(t *testing.T, got []string, err error, want ...string) {
	t.Helper()
	if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

func TestQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := serving(note("a"), note("b"), note("a"))
		p := pool(map[string]*fakeRelay{relayURL: r})
		defer p.Disconnect()
		// The same relay written three ways is one relay.
		got, err := query(t, p, relayURL, relayURL+"/", " WSS://Relay.Example:443")
		expect(t, got, err, "a", "b")
		got, err = query(t, p, relayURL)
		expect(t, got, err, "a", "b")
		if r.dials != 1 || r.log() != "REQ CLOSE REQ CLOSE" {
			t.Errorf("%d connections, sent %s", r.dials, r.log())
		}
	})
}

func TestUntrustworthyRelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		real := note("real")
		fake := real
		fake.Content = "fake"
		otherKind, _ := Sign(Template{CreatedAt: 1, Kind: 2, Content: "not asked for"}, secret)
		bad := &fakeRelay{reply: func(c *fakeConn, m []any) {
			if m[0] != "REQ" {
				return
			}
			c.send("EVENT", m[1], fake)
			c.send("EVENT", m[1], otherKind)
			c.send("EVENT", "unknown", note("wrong subscription"))
			for _, garbage := range []string{"", "{", "[]", "{}", "1", `["EVENT"]`, `["EVENT",1,2]`, `["EVENT","1",null]`,
				`["EVENT","1",{"kind":70000}]`, `["EVENT","1",{"tags":[[1]]}]`, `["OK"]`, `["OK","x"]`, `["CLOSED"]`, `["EOSE",{}]`, `["NOTICE","hi"]`, `["AUTH","x"]`} {
				c.incoming <- []byte(garbage)
			}
			c.send("EOSE", m[1])
			c.send("EOSE", m[1])
		}}
		good := serving(real)
		slowGood := &fakeRelay{reply: func(c *fakeConn, m []any) {
			time.Sleep(time.Second)
			good.reply(c, m)
		}}
		p := pool(map[string]*fakeRelay{"wss://bad": bad, "wss://good": slowGood})
		defer p.Disconnect()
		got, err := query(t, p, "wss://bad", "wss://good")
		expect(t, got, err, "real")
	})
}

func TestSignaturesAreCheckedOnceButAlways(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		real := note("real")
		unsigned, altered := real, real
		unsigned.Sig = note("other").Sig
		altered.Content = "altered"
		p := pool(map[string]*fakeRelay{"wss://bad": serving(unsigned, altered, unsigned), "wss://good": serving(real, real)})
		defer p.Disconnect()
		got, err := query(t, p, "wss://bad")
		expect(t, got, err)
		for range 2 {
			got, err = query(t, p, "wss://bad", "wss://good")
			expect(t, got, err, "real")
		}
		if len(p.signatures.valid) != 1 {
			t.Errorf("remembers %d signatures", len(p.signatures.valid))
		}
		// Not even a signature that is known to be valid proves the contents.
		got, err = query(t, p, "wss://bad")
		expect(t, got, err)
	})
}

func TestFailuresAreToldApartFromNoResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		down := &fakeRelay{fail: errors.New("refused")}
		empty := serving()
		silent := &fakeRelay{reply: func(*fakeConn, []any) {}}
		closing := &fakeRelay{reply: func(c *fakeConn, m []any) { c.send("CLOSED", m[1], "auth-required: log in") }}
		p := pool(map[string]*fakeRelay{"wss://down": down, "wss://empty": empty, "wss://silent": silent, "wss://closing": closing})
		defer p.Disconnect()
		if got, err := query(t, p, "wss://down", "wss://empty"); err != nil || len(got) != 0 {
			t.Errorf("one answered: %v, %v", got, err)
		}
		if _, err := query(t, p, "wss://down"); err == nil {
			t.Error("no error although no relay answered")
		}
		start := time.Now()
		if _, err := query(t, p, "wss://silent"); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != queryTimeout {
			t.Errorf("silent relay: %v after %v", err, time.Since(start))
		}
		var closed *ClosedError
		if _, err := query(t, p, "wss://closing"); !errors.As(err, &closed) || closed.Prefix() != "auth-required" {
			t.Errorf("closing relay: %v", err)
		}
		if strings.Contains(closing.log(), "CLOSE") {
			t.Error("sent CLOSE for a subscription the relay ended")
		}
		if _, err := query(t, p, "https://web", "nonsense"); err != ErrNoRelays {
			t.Errorf("no valid relays: %v", err)
		}
	})
}

func TestDeadRelaysAreSkippedForAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		down, up := &fakeRelay{fail: errors.New("refused")}, serving(note("a"))
		p := pool(map[string]*fakeRelay{"wss://down": down, "wss://up": up})
		defer p.Disconnect()
		for range 3 {
			query(t, p, "wss://down", "wss://up")
		}
		if down.dials != 1 {
			t.Errorf("dialed the dead relay %d times", down.dials)
		}
		if query(t, p, "wss://down"); down.dials != 2 {
			t.Error("didn't try the dead relay although it was the only one")
		}
		time.Sleep(failureBackoff)
		if query(t, p, "wss://down", "wss://up"); down.dials != 3 {
			t.Error("didn't try the dead relay again later")
		}
	})
}

func TestSilentRelaysAreSkippedForAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		up := serving(note("a"))
		silent := &fakeRelay{reply: func(*fakeConn, []any) {}}
		p := pool(map[string]*fakeRelay{"wss://silent": silent, "wss://up": up})
		defer p.Disconnect()
		took := func(want time.Duration) {
			t.Helper()
			start := time.Now()
			got, err := query(t, p, "wss://silent", "wss://up")
			expect(t, got, err, "a")
			if time.Since(start) != want {
				t.Errorf("took %v, want %v", time.Since(start), want)
			}
		}
		took(queryTimeout)
		took(0)
		if urls := p.Reachable([]string{"wss://silent", "wss://up"}); len(urls) != 1 {
			t.Errorf("got %v", urls)
		}
		silent.current.send("NOTICE", "back")
		synctest.Wait()
		took(queryTimeout)
		time.Sleep(failureBackoff)
		took(queryTimeout)
		if silent.dials != 1 {
			t.Errorf("connected %d times", silent.dials)
		}

		// Giving up early says nothing about the relay.
		time.Sleep(failureBackoff)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		p.Query(ctx, []string{"wss://silent"}, notes, func(Event) {})
		if len(p.Reachable([]string{"wss://silent", "wss://up"})) != 2 {
			t.Error("skipped after a short wait")
		}
	})
}

func TestReconnectsAfterIdleDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRelay{}
		drops := 1
		r.reply = func(c *fakeConn, m []any) {
			if m[0] == "REQ" && drops > 0 {
				drops--
				c.Close()
				return
			}
			serving(note("a")).reply(c, m)
		}
		p := pool(map[string]*fakeRelay{relayURL: r})
		defer p.Disconnect()
		got, err := query(t, p, relayURL)
		expect(t, got, err, "a")
		drops = 100
		if _, err := query(t, p, relayURL); !errors.Is(err, errDisconnected) {
			t.Errorf("got %v", err)
		}
	})
}

func TestSubscribe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := serving(note("stored"))
		p := pool(map[string]*fakeRelay{relayURL: r})
		defer p.Disconnect()
		ctx, cancel := context.WithCancel(t.Context())
		var mu sync.Mutex
		var got []string
		done := make(chan error)
		go func() {
			done <- p.Subscribe(ctx, []string{relayURL}, notes, func(e Event) {
				mu.Lock()
				defer mu.Unlock()
				got = append(got, e.Content)
			})
		}()
		synctest.Wait()
		r.current.send("EVENT", "1", note("live"))
		synctest.Wait()
		r.current.Close() // the stored event comes again, but only counts once
		time.Sleep(2 * minRetry)
		synctest.Wait()
		r.current.send("EVENT", "1", note("after reconnecting"))
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		expect(t, got, nil, "stored", "live", "after reconnecting")
		if r.log() != "REQ REQ CLOSE" {
			t.Errorf("sent %s", r.log())
		}
	})
}

func TestSubscribeBacksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		down := &fakeRelay{fail: errors.New("refused")}
		denied := &fakeRelay{reply: func(c *fakeConn, m []any) { c.send("CLOSED", m[1], "restricted: members only") }}
		p := pool(map[string]*fakeRelay{"wss://down": down, "wss://denied": denied})
		defer p.Disconnect()
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		p.Subscribe(ctx, []string{"wss://down", "wss://denied"}, notes, func(Event) {})
		if down.dials < 30 || down.dials > 130 {
			t.Errorf("dialed a dead relay %d times in an hour", down.dials)
		}
		if denied.log() != "REQ" {
			t.Errorf("kept asking a relay that refused: %s", denied.log())
		}
	})
}

func acking(ok bool, message string, params ...any) *fakeRelay {
	return &fakeRelay{reply: func(c *fakeConn, m []any) {
		if m[0] == "EVENT" {
			c.send(append([]any{"OK", m[1].(map[string]any)["id"], ok, message}, params...)...)
		}
	}}
}

func TestPublish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		silent := &fakeRelay{reply: func(*fakeConn, []any) {}}
		p := pool(map[string]*fakeRelay{
			"wss://ok": acking(true, ""), "wss://no": acking(false, "blocked: spam"), "wss://dup": acking(false, "duplicate: have it"),
			"wss://down": {fail: errors.New("refused")}, "wss://silent": silent,
		})
		defer p.Disconnect()
		start := time.Now()
		if err := p.Publish(t.Context(), []string{"wss://silent", "wss://no", "wss://down", "wss://ok"}, note("a")); err != nil || time.Since(start) != 0 {
			t.Errorf("one accepted: %v after %v", err, time.Since(start))
		}
		if err := p.Publish(t.Context(), []string{"wss://dup"}, note("a")); err != nil {
			t.Errorf("duplicate: %v", err)
		}
		err := p.Publish(t.Context(), []string{"wss://no", "wss://down", "wss://silent"}, note("a"))
		if err == nil || !strings.Contains(err.Error(), "spam") || !strings.Contains(err.Error(), "refused") || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("none accepted: %v", err)
		}
		forged := note("a")
		forged.Content = "b"
		if err := p.Publish(t.Context(), []string{"wss://ok"}, forged); err == nil {
			t.Error("sent an unsigned event")
		}
		time.Sleep(publishTimeout)
	})
}

func TestRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limited := true
		r := &fakeRelay{}
		r.reply = func(c *fakeConn, m []any) {
			if limited {
				limited = false
				acking(false, "rate-limited: slow down", "2500").reply(c, m)
				return
			}
			acking(true, "").reply(c, m)
		}
		p := pool(map[string]*fakeRelay{relayURL: r})
		defer p.Disconnect()
		if err := p.Publish(t.Context(), []string{relayURL}, note("a")); err == nil {
			t.Error("rate-limited event reported as accepted")
		}
		start := time.Now()
		if err := p.Publish(t.Context(), []string{relayURL}, note("a")); err != nil || time.Since(start) != 2500*time.Millisecond {
			t.Errorf("got %v after %v", err, time.Since(start))
		}
	})
}

func TestModesBlockTraffic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		blocked := errors.New("blocked")
		r := acking(true, "")
		var readErr, publishErr error = blocked, blocked
		p := NewPool(r.dial, func() error { return readErr }, func() error { return publishErr })
		defer p.Disconnect()
		if _, err := query(t, p, relayURL); err != blocked {
			t.Errorf("query: %v", err)
		}
		if err := p.Subscribe(t.Context(), []string{relayURL}, notes, nil); err != blocked {
			t.Errorf("subscribe: %v", err)
		}
		if err := p.Publish(t.Context(), []string{relayURL}, note("a")); err != blocked {
			t.Errorf("publish: %v", err)
		}
		if r.dials != 0 {
			t.Error("connected although blocked")
		}
		// Reading is allowed and the connection is open, but publishing isn't.
		readErr = nil
		query(t, p, relayURL)
		p.Publish(t.Context(), []string{relayURL}, note("a"))
		if strings.Contains(r.log(), "EVENT") {
			t.Errorf("published although blocked: %s", r.log())
		}
	})
}

func TestConcurrentQueriesShareOneConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := serving(note("a"))
		p := pool(map[string]*fakeRelay{relayURL: r})
		defer p.Disconnect()
		var wg sync.WaitGroup
		for range 50 {
			wg.Go(func() {
				got, err := query(t, p, relayURL)
				expect(t, got, err, "a")
			})
		}
		wg.Wait()
		if r.dials != 1 {
			t.Errorf("%d connections", r.dials)
		}
	})
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"wss://A.Example/": "wss://a.example", "wss://a:443/x/": "wss://a/x", "ws://a:80": "ws://a", "wss://a/X?y=1#z": "wss://a/X?y=1",
	} {
		if got, err := NormalizeURL(in); err != nil || got != want {
			t.Errorf("%s: got %s, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "a.example", "https://a", "wss://", "wss://user:pw@a", "://"} {
		if got, err := NormalizeURL(in); err == nil {
			t.Errorf("%q accepted as %s", in, got)
		}
	}
}

func TestCount(t *testing.T) {
	answers := map[string][]any{
		"counts": {"COUNT", "1", map[string]any{"count": 5, "approximate": true}}, "refuses": {"CLOSED", "1", "error: no"},
		"ignores": {"NOTICE", "what?"}, "lies": {"COUNT", "1", map[string]any{"count": -5}}, "other": {"COUNT", "9", map[string]any{"count": 50}},
	}
	for name, answer := range answers {
		synctest.Test(t, func(t *testing.T) {
			relay := &fakeRelay{reply: func(c *fakeConn, message []any) { c.send(answer...) }}
			allow := func() error { return nil }
			p := NewPool(relay.dial, allow, allow)
			defer p.Disconnect()
			notes := Filter{Kinds: []uint16{1}}
			start := time.Now()
			n, ok := p.Count(t.Context(), []string{relayURL}, notes)
			if ok != (name == "counts") || ok && n != 5 {
				t.Errorf("%s: got %d, %v", name, n, ok)
			}
			if time.Since(start) > countTimeout {
				t.Errorf("%s: took %v", name, time.Since(start))
			}
			before := relay.log()
			p.Count(t.Context(), []string{relayURL}, notes)
			if asked := relay.log() != before; asked != ok {
				t.Errorf("%s: asked again: %v", name, asked)
			}
		})
	}
}
