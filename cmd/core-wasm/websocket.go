//go:build js && wasm

package main

import (
	"context"
	"errors"
	"io"
	"sync"
	"syscall/js"

	"charshare/core/nostr"
)

// browserConn is a WebSocket. Its callbacks must not block, so incoming
// messages wait in a queue.
type browserConn struct {
	socket js.Value
	events []js.Func // released once closed

	mu       sync.Mutex
	queue    [][]byte
	isClosed bool
	changed  chan struct{} // has room for one signal
	opened   chan struct{}
	closed   chan struct{}
}

func browserDial(ctx context.Context, url string) (conn nostr.Conn, err error) {
	defer func() {
		// The constructor throws for addresses the page may not use, such as
		// ws:// from an HTTPS page.
		if r := recover(); r != nil {
			conn, err = nil, errors.New("this browser doesn't allow connecting to the relay")
		}
	}()
	c := &browserConn{
		socket:  js.Global().Get("WebSocket").New(url),
		changed: make(chan struct{}, 1), opened: make(chan struct{}), closed: make(chan struct{}),
	}
	c.on("open", func(js.Value) { close(c.opened) })
	c.on("message", func(event js.Value) {
		data := event.Get("data")
		if data.Type() != js.TypeString {
			return // NIP-01 only has text messages
		}
		c.mu.Lock()
		c.queue = append(c.queue, []byte(data.String()))
		c.mu.Unlock()
		c.signal()
	})
	c.on("close", func(js.Value) { c.finish() })
	select {
	case <-c.opened:
		return c, nil
	case <-c.closed:
		return nil, errors.New("could not connect")
	case <-ctx.Done():
		c.Close()
		return nil, ctx.Err()
	}
}

func (c *browserConn) on(event string, handle func(js.Value)) {
	f := js.FuncOf(func(_ js.Value, args []js.Value) any {
		handle(args[0])
		return nil
	})
	c.events = append(c.events, f)
	c.socket.Set("on"+event, f)
}

func (c *browserConn) signal() {
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

func (c *browserConn) finish() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isClosed {
		return
	}
	c.isClosed = true
	close(c.closed)
	for _, name := range []string{"onopen", "onmessage", "onclose"} {
		c.socket.Set(name, js.Null())
	}
	for _, f := range c.events {
		f.Release()
	}
}

func (c *browserConn) Read() ([]byte, error) {
	for {
		c.mu.Lock()
		if len(c.queue) > 0 {
			message := c.queue[0]
			c.queue = c.queue[1:]
			c.mu.Unlock()
			return message, nil
		}
		c.mu.Unlock()
		select {
		case <-c.changed:
		case <-c.closed:
			return nil, io.EOF
		}
	}
}

func (c *browserConn) Write(_ context.Context, data []byte) error {
	if c.socket.Get("readyState").Int() != 1 {
		return io.ErrClosedPipe
	}
	c.socket.Call("send", string(data))
	return nil
}

// Close doesn't wait for the relay's answer, which may never come.
func (c *browserConn) Close() error {
	c.socket.Call("close")
	c.finish()
	return nil
}
