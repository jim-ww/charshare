//go:build !js

package nostr

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"charshare/core/jsonx"
	"charshare/core/network"
)

func TestNativeConnectionFollowsNetworkSettings(t *testing.T) {
	big := note(strings.Repeat("é", 500_000))
	connections := make(chan struct{}, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		connections <- struct{}{}
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var message []any
			jsonx.Unmarshal(data, &message)
			if message[0] != "REQ" {
				continue
			}
			for _, reply := range [][]any{{"EVENT", message[1], big}, {"EOSE", message[1]}} {
				data, _ := jsonx.Marshal(reply)
				conn.Write(r.Context(), websocket.MessageText, data)
			}
		}
	}))
	defer server.Close()
	url := strings.Replace(server.URL, "http", "ws", 1)

	policy := network.NewPolicy(network.Settings{Mode: network.Download})
	p := NewPool(NativeDial(policy.Client(network.Read)),
		func() error { return policy.Allow(network.Read) }, func() error { return policy.Allow(network.Publish) })
	defer p.Disconnect()
	policy.OnChange(p.Disconnect)

	got, err := query(t, p, url)
	expect(t, got, err, big.Content)
	if err := p.Publish(t.Context(), []string{url}, note("a")); !network.IsBlocked(err) {
		t.Errorf("publish in download mode: %v", err)
	}
	policy.Set(network.Settings{Mode: network.Offline})
	if _, err := query(t, p, url); !network.IsBlocked(err) {
		t.Errorf("query while offline: %v", err)
	}
	policy.Set(network.Settings{Mode: network.Full})
	got, err = query(t, p, url)
	expect(t, got, err, big.Content)
	if len(connections) != 2 {
		t.Errorf("%d connections, want the first dropped on going offline", len(connections))
	}
}
