// Package network decides which connections the app may make, based on what
// they are for and the address they actually reach.
package network

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
)

// Mode is the user's choice of what may leave this computer.
type Mode string

const (
	Offline  Mode = "offline"  // only this computer
	Download Mode = "download" // read public data, send nothing of the user's
	Full     Mode = "full"
)

// Purpose is what a request is for. Every request must state one.
type Purpose int

const (
	_       Purpose = iota
	Read            // fetch public data: relays, images
	Publish         // send events or files
	AI              // send conversations to a language model
)

// Scope is how far a request may go.
type Scope int

const (
	Nowhere Scope = iota
	ThisComputer
	LocalNetwork
	Anywhere
)

// BlockedError explains why a connection was refused.
type BlockedError struct {
	Mode    Mode
	Purpose Purpose
	Address string // empty if the purpose isn't allowed at all
}

func (e *BlockedError) Error() string {
	what := map[Purpose]string{Read: "downloading", Publish: "publishing", AI: "remote AI"}[e.Purpose]
	if what == "" {
		what = "this request"
	}
	if e.Address != "" {
		return fmt.Sprintf("%s mode blocks %s from connecting to %s", e.Mode, what, e.Address)
	}
	return fmt.Sprintf("%s mode blocks %s", e.Mode, what)
}

type Settings struct {
	Mode Mode `json:"mode"`
	// RemoteAI allows AI servers on the internet in download mode.
	RemoteAI bool `json:"remoteAI"`
}

// Policy holds the current settings. The zero value blocks everything.
type Policy struct {
	mu       sync.Mutex
	settings Settings
	onChange []func()
}

func NewPolicy(s Settings) *Policy { return &Policy{settings: s} }

func (p *Policy) Settings() Settings {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.settings
}

// Set changes the settings, then calls the OnChange functions so that open
// connections can be dropped.
func (p *Policy) Set(s Settings) {
	p.mu.Lock()
	p.settings = s
	callbacks := p.onChange
	p.mu.Unlock()
	for _, f := range callbacks {
		f()
	}
}

func (p *Policy) OnChange(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onChange = append(p.onChange[:len(p.onChange):len(p.onChange)], f)
}

// Scope returns how far requests for a purpose may currently go. Anything
// not listed is blocked.
func (p *Policy) Scope(purpose Purpose) Scope {
	s := p.Settings()
	switch purpose {
	case Read, Publish, AI:
	default:
		return Nowhere
	}
	switch s.Mode {
	case Full:
		return Anywhere
	case Download:
		switch {
		case purpose == Read, purpose == AI && s.RemoteAI:
			return Anywhere
		case purpose == AI:
			return LocalNetwork
		}
	case Offline:
		if purpose == AI {
			return ThisComputer
		}
	}
	return Nowhere
}

// Allow returns an error if a purpose is blocked whatever the address.
func (p *Policy) Allow(purpose Purpose) error {
	if p.Scope(purpose) == Nowhere {
		return p.blocked(purpose, "")
	}
	return nil
}

func (p *Policy) blocked(purpose Purpose, address string) error {
	return &BlockedError{Mode: p.Settings().Mode, Purpose: purpose, Address: address}
}

func (s Scope) contains(ip netip.Addr) bool {
	ip = ip.Unmap()
	switch s {
	case Anywhere:
		return true
	case LocalNetwork:
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	case ThisComputer:
		return ip.IsLoopback()
	}
	return false
}

// isThisComputer recognizes names that need no DNS lookup, which would itself
// reveal the address being visited.
func isThisComputer(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// IsBlocked reports whether err was caused by the user's network settings.
func IsBlocked(err error) bool {
	var blocked *BlockedError
	return errors.As(err, &blocked)
}
