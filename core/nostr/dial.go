//go:build !js

package nostr

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

const (
	pingInterval   = 30 * time.Second
	pingTimeout    = 10 * time.Second
	maxMessageSize = 8 << 20
)

type nativeConn struct {
	conn   *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
}

// NativeDial opens WebSockets through client, which decides what's allowed.
func NativeDial(client *http.Client) Dial {
	return func(ctx context.Context, url string) (Conn, error) {
		conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client})
		if err != nil {
			return nil, err
		}
		conn.SetReadLimit(maxMessageSize)
		c := &nativeConn{conn: conn}
		c.ctx, c.cancel = context.WithCancel(context.Background())
		go c.keepAlive()
		return c, nil
	}
}

// keepAlive notices connections that died without being closed.
func (c *nativeConn) keepAlive() {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(c.ctx, pingTimeout)
			err := c.conn.Ping(ctx)
			cancel()
			if err != nil {
				c.Close()
				return
			}
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *nativeConn) Read() ([]byte, error) {
	_, data, err := c.conn.Read(c.ctx)
	return data, err
}

func (c *nativeConn) Write(ctx context.Context, data []byte) error {
	return c.conn.Write(ctx, websocket.MessageText, data)
}

func (c *nativeConn) Close() error {
	c.cancel()
	return c.conn.CloseNow()
}
