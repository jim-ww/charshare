//go:build !js

package network

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func get(c *http.Client, url string) error {
	response, err := c.Get(url)
	if err == nil {
		response.Body.Close()
	}
	return err
}

func TestClient(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if target := r.URL.Query().Get("to"); target != "" {
			http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		}
	}))
	defer server.Close()
	byName := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)

	p := NewPolicy(Settings{Mode: Offline})
	ai, read := p.Client(AI), p.Client(Read)
	for _, url := range []string{server.URL, byName} {
		if err := get(ai, url); err != nil {
			t.Errorf("local AI blocked: %v", err)
		}
	}
	if err := get(read, server.URL); !IsBlocked(err) {
		t.Errorf("offline read: %v", err)
	}
	// 192.0.2.1 is reserved for documentation, so nothing answers there.
	for _, target := range []string{"http://192.0.2.1/", "http://192.168.0.1/", "http://example.invalid/"} {
		if err := get(ai, target); !IsBlocked(err) {
			t.Errorf("offline AI to %s: %v", target, err)
		}
		if err := get(ai, server.URL+"?to="+url.QueryEscape(target)); !IsBlocked(err) {
			t.Errorf("offline AI redirected to %s: %v", target, err)
		}
	}
	p.Set(Settings{Mode: Download})
	if err := get(ai, server.URL+"?to="+url.QueryEscape("http://192.0.2.1/")); !IsBlocked(err) {
		t.Errorf("download AI redirected to the internet: %v", err)
	}
	if err := get(read, server.URL); err != nil {
		t.Errorf("download read: %v", err)
	}
	// The connection is still open, but must not be used any more.
	hits = 0
	p.Set(Settings{Mode: Offline})
	if err := get(read, server.URL); !IsBlocked(err) || hits != 0 {
		t.Errorf("reused a connection after going offline: %v, %d hits", err, hits)
	}
}

func TestProxyCannotHideTheDestination(t *testing.T) {
	hits := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	err := get(NewPolicy(Settings{Mode: Download}).Client(AI), "http://192.0.2.1/")
	if !IsBlocked(err) || hits != 0 {
		t.Errorf("got %v, %d hits", err, hits)
	}
}
