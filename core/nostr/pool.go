package nostr

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	queryTimeout   = 10 * time.Second
	publishTimeout = 10 * time.Second
	countTimeout   = 4 * time.Second
	minRetry       = time.Second
	maxRetry       = time.Minute
)

// ErrNoRelays means that the user has removed all relays, to stay offline.
var ErrNoRelays = errors.New("No relays are configured. Add one in Settings → Network.")

// Pool talks to many relays, keeping one connection to each.
type Pool struct {
	dial Dial
	// allow decides whether reading or publishing is currently permitted.
	allowRead, allowPublish func() error

	mu     sync.Mutex
	relays map[string]*relay

	signatures signatures
}

func NewPool(dial Dial, allowRead, allowPublish func() error) *Pool {
	return &Pool{dial: dial, allowRead: allowRead, allowPublish: allowPublish, relays: map[string]*relay{}}
}

// Disconnect closes every connection. Later calls open new ones.
func (p *Pool) Disconnect() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range p.relays {
		r.disconnect()
	}
}

// NormalizeURL returns a canonical relay URL, so one relay written in two
// ways is used once.
func NormalizeURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if u.Scheme != "wss" && u.Scheme != "ws" || u.Hostname() == "" || u.User != nil {
		return "", fmt.Errorf("%q is not a relay address", raw)
	}
	if u.Scheme == "wss" && u.Port() == "443" || u.Scheme == "ws" && u.Port() == "80" {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	u.Path, u.Fragment = strings.TrimRight(u.Path, "/"), ""
	return u.String(), nil
}

func (p *Pool) lookup(urls []string) []*relay {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []*relay
	seen := map[string]bool{}
	for _, raw := range urls {
		address, err := NormalizeURL(raw)
		if err != nil || seen[address] {
			continue
		}
		seen[address] = true
		if p.relays[address] == nil {
			p.relays[address] = newRelay(address, p.dial)
		}
		out = append(out, p.relays[address])
	}
	return out
}

// Reachable leaves out relays that failed recently, unless that leaves none.
func (p *Pool) Reachable(urls []string) []string {
	var all, working []string
	for _, r := range p.lookup(urls) {
		all = append(all, r.url)
		if !r.recentlyFailed() {
			working = append(working, r.url)
		}
	}
	if len(working) == 0 {
		return all
	}
	return working
}

// Query passes every stored event matching filter to event, one at a time and
// without duplicates, as they arrive. event must not wait for other relay
// traffic. It fails only if no relay answered, so that "nothing found" and
// "network down" can be told apart. If just some didn't answer, missing says
// why.
func (p *Pool) Query(ctx context.Context, urls []string, filter Filter, event func(Event)) (missing []error, err error) {
	if err := p.allowRead(); err != nil {
		return nil, err
	}
	if filter.Impossible() {
		return nil, nil
	}
	relays := p.lookup(urls)
	if len(relays) == 0 {
		return nil, ErrNoRelays
	}
	// Skip relays known to be down, unless that leaves none.
	force := true
	for _, r := range relays {
		force = force && r.recentlyFailed()
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	d := p.newDelivery(event)
	defer d.stop()
	results := make(chan error, len(relays))
	for _, r := range relays {
		go func() {
			err := withLink(ctx, r, force, func(l *link) error { return queryLink(ctx, l, filter, d.receive) })
			if err != nil {
				err = fmt.Errorf("%s: %w", r.url, err)
			}
			results <- err
		}()
	}
	for range relays {
		if err := <-results; err != nil {
			missing = append(missing, err)
		}
	}
	d.finish()
	if len(missing) == len(relays) && d.count() == 0 {
		return nil, errors.Join(missing...)
	}
	return missing, nil
}

var errCantCount = errors.New("the relay doesn't count events")

// Count returns the highest number of matching events any relay knows of
// (NIP-45), or false if none of them can tell.
func (p *Pool) Count(ctx context.Context, urls []string, filter Filter) (int, bool) {
	if p.allowRead() != nil || filter.Impossible() {
		return 0, false
	}
	// Connecting may take as long as the answer.
	ctx, cancel := context.WithTimeout(ctx, 2*countTimeout)
	defer cancel()
	relays := p.lookup(urls)
	results := make(chan int, len(relays))
	for _, r := range relays {
		go func() {
			r.mu.Lock()
			cantCount := r.cantCount
			r.mu.Unlock()
			n := -1
			if !cantCount {
				err := withLink(ctx, r, false, func(l *link) (err error) {
					answerCtx, cancel := context.WithTimeout(ctx, countTimeout)
					defer cancel()
					n, err = l.count(answerCtx, filter)
					return err
				})
				if err != nil {
					n = -1
				}
				if errors.Is(err, errCantCount) && ctx.Err() == nil {
					r.mu.Lock()
					r.cantCount = true
					r.mu.Unlock()
				}
			}
			results <- n
		}()
	}
	highest := -1
	for range relays {
		highest = max(highest, <-results)
	}
	return max(highest, 0), highest >= 0
}

// withLink runs f on the relay's connection. If that turns out to have died
// while idle, f runs again on a new one.
func withLink(ctx context.Context, r *relay, force bool, f func(*link) error) error {
	for attempt := 0; ; attempt++ {
		l, err := r.connect(ctx, force)
		if err != nil {
			return err
		}
		if err := f(l); attempt > 0 || !errors.Is(err, errDisconnected) {
			return err
		}
	}
}

func queryLink(ctx context.Context, l *link, filter Filter, event func(Event)) error {
	s, err := l.subscribe(ctx, filter, event)
	if err != nil {
		return err
	}
	defer s.close()
	asked, heard := time.Now(), l.heard.Load()
	select {
	case <-s.stored:
		return nil
	case err := <-s.ended:
		select {
		case <-s.stored: // it ended the subscription after answering
			return nil
		default:
			return err
		}
	case <-l.done:
		return errDisconnected
	case <-ctx.Done():
		if time.Since(asked) >= silenceTimeout && l.heard.Load() == heard {
			l.relay.setFailed(true)
		}
		return ctx.Err()
	}
}

// Subscribe passes matching events to event, stored ones first, until ctx
// ends. It reconnects as needed.
func (p *Pool) Subscribe(ctx context.Context, urls []string, filter Filter, event func(Event)) error {
	if err := p.allowRead(); err != nil {
		return err
	}
	if filter.Impossible() {
		return nil
	}
	relays := p.lookup(urls)
	if len(relays) == 0 {
		return ErrNoRelays
	}
	d := p.newDelivery(event)
	defer d.stop()
	var wg sync.WaitGroup
	for _, r := range relays {
		wg.Go(func() { p.follow(ctx, r, filter, d.receive) })
	}
	wg.Wait()
	return ctx.Err()
}

func (p *Pool) follow(ctx context.Context, r *relay, filter Filter, event func(Event)) {
	delay := minRetry
	for ctx.Err() == nil {
		connected, err := false, p.allowRead()
		if err == nil {
			connected, err = followOnce(ctx, r, filter, event)
		}
		var closed *ClosedError
		if errors.As(err, &closed) && closed.Prefix() != "rate-limited" && closed.Prefix() != "error" {
			return // asking again won't change the answer
		}
		if connected {
			delay = minRetry
		}
		// Spread out reconnects so clients don't all return at once.
		timer := time.NewTimer(delay/2 + rand.N(delay))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
		delay = min(delay*2, maxRetry)
	}
}

// followOnce reports whether the relay delivered its stored events.
func followOnce(ctx context.Context, r *relay, filter Filter, event func(Event)) (bool, error) {
	l, err := r.connect(ctx, true)
	if err != nil {
		return false, err
	}
	s, err := l.subscribe(ctx, filter, event)
	if err != nil {
		return false, err
	}
	defer s.close()
	delivered, stored := false, s.stored
	for {
		select {
		case <-stored:
			delivered, stored = true, nil
		case err := <-s.ended:
			return delivered, err
		case <-l.done:
			return delivered, errDisconnected
		case <-ctx.Done():
			return delivered, ctx.Err()
		}
	}
}

// Publish sends an event to all relays, returning once one accepts it while
// the others continue in the background. It fails if none accept it.
func (p *Pool) Publish(ctx context.Context, urls []string, e Event) error {
	if err := p.allowPublish(); err != nil {
		return err
	}
	if !e.Verify() {
		return errors.New("event is not correctly signed")
	}
	relays := p.lookup(urls)
	if len(relays) == 0 {
		return ErrNoRelays
	}
	results := make(chan error, len(relays))
	for _, r := range relays {
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTimeout)
			defer cancel()
			err := withLink(ctx, r, true, func(l *link) error {
				// The user may have changed the mode while connecting.
				if err := p.allowPublish(); err != nil {
					return err
				}
				return l.publish(ctx, e)
			})
			if err != nil {
				err = fmt.Errorf("%s: %w", r.url, err)
			}
			results <- err
		}()
	}
	var failures []error
	for range relays {
		select {
		case err := <-results:
			if err == nil {
				return nil
			}
			failures = append(failures, err)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.Join(failures...)
}

// signature is a claim that an event was signed. As the ID is a hash that also
// covers the public key, checking it once is enough.
type signature struct{ id, sig string }

// signatures remembers which were valid, because relays and queries often
// return the same events.
type signatures struct {
	mu    sync.Mutex
	valid map[signature]bool
}

const maxSignatures = 10_000

// check needs an event whose ID matches its contents.
func (s *signatures) check(e Event) bool {
	key := signature{e.ID, e.Sig}
	s.mu.Lock()
	known := s.valid[key]
	s.mu.Unlock()
	if known {
		return true
	}
	if !e.signatureMatches() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.valid == nil || len(s.valid) >= maxSignatures {
		s.valid = map[signature]bool{}
	}
	s.valid[key] = true
	return true
}

// delivery merges events from several relays.
type delivery struct {
	event      func(Event)
	signatures *signatures
	checking   sync.WaitGroup

	mu      sync.Mutex
	seen    map[string]bool
	claimed map[signature]bool // checked already, or being checked
	ended   bool               // takes no more events
	stopped bool               // delivers none either
}

func (p *Pool) newDelivery(event func(Event)) *delivery {
	return &delivery{event: event, signatures: &p.signatures, seen: map[string]bool{}, claimed: map[signature]bool{}}
}

func (d *delivery) receive(e Event) {
	d.mu.Lock()
	known := d.stopped || d.seen[e.ID]
	d.mu.Unlock()
	// An ID only counts as seen once verified. Otherwise a relay could hide
	// an event by sending a fake with the same ID first.
	if known || !e.idMatches() || !d.claim(e) {
		return
	}
	defer d.checking.Done()
	if !d.signatures.check(e) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped || d.seen[e.ID] {
		return
	}
	d.seen[e.ID] = true
	d.event(e)
}

// claim returns false if the same event from another relay is being checked,
// which leaves this one free to go on with the next event.
func (d *delivery) claim(e Event) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := signature{e.ID, e.Sig}
	if d.ended || d.stopped || d.claimed[key] {
		return false
	}
	d.claimed[key] = true
	d.checking.Add(1)
	return true
}

// finish waits for events that are still being checked.
func (d *delivery) finish() {
	d.mu.Lock()
	d.ended = true
	d.mu.Unlock()
	d.checking.Wait()
}

func (d *delivery) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = true
}

func (d *delivery) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.seen)
}
