package main

import (
	"sync"

	"charshare/native"
)

// proxyImportReceived is the Wails event that tells the frontend to get new
// requests with ProxyImportRequests.
const proxyImportReceived = "proxy-import:received"

type proxyImport struct {
	server native.SiteImport

	mu       sync.Mutex
	requests []string
}

// StartProxyImportServer starts a local server to import from chat sites.
// Returns an error message, or "" on success, as the next function.
func (a *App) StartProxyImportServer() string {
	return message(a.proxyImport.server.Start(func(body []byte) {
		a.proxyImport.mu.Lock()
		a.proxyImport.requests = append(a.proxyImport.requests, string(body))
		a.proxyImport.mu.Unlock()
		a.app.Event.Emit(proxyImportReceived)
	}))
}

func (a *App) StopProxyImportServer() string { return message(a.proxyImport.server.Stop()) }

// ProxyImportRequests returns the JSON of the requests that have come since
// the last time.
func (a *App) ProxyImportRequests() []string {
	a.proxyImport.mu.Lock()
	defer a.proxyImport.mu.Unlock()
	requests := a.proxyImport.requests
	a.proxyImport.requests = nil
	return requests
}

func message(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}
