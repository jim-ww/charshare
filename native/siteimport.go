package native

import (
	"io"
	"net"
	"net/http"
	"sync"
)

// SiteImportURL is what the user enters in the custom AI settings of a chat
// site. The request comes from their own browser, so it reaches this computer.
const SiteImportURL = "http://localhost:8787/v1/chat/completions"

const siteImportAddress = "127.0.0.1:8787"

const siteImportReply = `{"id":"chatcmpl-charshare-import","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"Received by Charshare. You can close this chat now."},"finish_reason":"stop"}]}`

// SiteImport poses as an AI server, to receive the character and conversation
// that chat sites send to one. See card.ParseSiteChat.
type SiteImport struct {
	mu     sync.Mutex
	server *http.Server
}

// Start calls receive with the body of each request, until Stop.
func (s *SiteImport) Start(receive func(body []byte)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server != nil {
		return nil
	}
	listener, err := net.Listen("tcp", siteImportAddress)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		// The page of the chat site needs these to be allowed to send anything.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		switch r.Method {
		case http.MethodOptions:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			receive(body)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, siteImportReply)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	s.server = &http.Server{Handler: mux}
	go s.server.Serve(listener)
	return nil
}

func (s *SiteImport) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server == nil {
		return nil
	}
	err := s.server.Close()
	s.server = nil
	return err
}

func (s *SiteImport) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.server != nil
}
