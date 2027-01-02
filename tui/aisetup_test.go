package tui

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/gdamore/tcell/v3"

	"charshare/core/ai"
	"charshare/core/api"
	"charshare/core/data"
	"charshare/core/network"
)

// fakeEngine is an Ollama that isn't installed yet.
type fakeEngine struct {
	mu      sync.Mutex
	state   ai.EngineState
	install chan error // what Install waits for
}

func (e *fakeEngine) is() ai.EngineState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

func (e *fakeEngine) become(state ai.EngineState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state = state
}

func (e *fakeEngine) Status(context.Context) (ai.EngineStatus, error) {
	return ai.EngineStatus{Provider: data.Ollama, State: e.is(), Size: 1_500_000_000, Erasable: e.is() == ai.EngineReady}, nil
}

func (e *fakeEngine) Install(ctx context.Context, emit func(ai.Progress)) error {
	emit(ai.Progress{Done: 300_000_000, Total: 1_500_000_000})
	select {
	case err := <-e.install:
		if err == nil {
			e.become(ai.EngineStopped)
		}
		return err
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (e *fakeEngine) Start(context.Context) error {
	if e.is() == ai.EngineMissing {
		return errors.New("not installed")
	}
	e.become(ai.EngineReady)
	return nil
}

func (e *fakeEngine) Stop()        {}
func (e *fakeEngine) Erase() error { e.become(ai.EngineMissing); return nil }

// fetch answers like Ollama once it runs.
func (e *fakeEngine) fetch(_ context.Context, r ai.Request) (*ai.Response, error) {
	_, path, _ := strings.Cut(r.URL, "/api/")
	if path != "v1/chat/completions" && e.is() != ai.EngineReady {
		return nil, errors.New("connection refused")
	}
	body := map[string]string{
		"tags":                `{"models":[]}`,
		"pull":                `{"status":"pulling","digest":"a","total":10,"completed":10}` + "\n" + `{"status":"success"}`,
		"v1/chat/completions": `data: {"choices":[{"delta":{"content":"Hi"}}]}` + "\n\ndata: [DONE]\n\n",
		"chat":                `{"message":{"content":"Ahoy"}}` + "\n" + `{"done":true,"done_reason":"stop"}`,
	}[path]
	return &ai.Response{Status: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func startWithEngine(t *testing.T, mode network.Mode, state ai.EngineState) (*fixture, *fakeEngine) {
	prepare(t, mode, func(s *api.Services) {
		chat, err := s.Data.CreateChat(addCharacter(t, s, "Aria").ID, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Data.AddMessage(chat.ID, data.RoleCharacter, "Hi"); err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, nil)
	e := &fakeEngine{state: state, install: make(chan error)}
	f.do(func() { f.platform.Engine, f.AI.Engine, f.AI.Fetch = e, e, e.fetch })
	return f, e
}

func TestAISetup(t *testing.T) {
	f, e := startWithEngine(t, network.Full, ai.EngineMissing)
	f.until(func() bool { return len(f.chatOrder) == 1 })
	f.do(func() { f.App.visit(route{page: "chats", id: f.chatOrder[0]}) })
	f.see("Characters need an AI")
	f.press("chat/setup")
	f.press("aisetup/local")
	f.press("aisetup/no")
	f.see("Download (1.5 GB)")
	f.press("aisetup/install")
	f.see("300 MB of 1.5 GB · 20%")
	f.press("aisetup/stop")
	f.see("Download (1.5 GB)")
	f.unsee(m("ai_setup_failed"))

	f.press("aisetup/install")
	e.install <- errors.New("no space left")
	f.see("That didn't work.")
	f.press("aisetup/details")
	f.see("no space left")

	// It goes on while the dialog is closed.
	f.press("aisetup/install")
	f.press("aisetup/close")
	f.unsee(m("ai_setup_title"))
	f.see(m("ai_setup_getting_engine"))
	e.install <- nil
	f.noticed(m("ai_setup_engine_ready"))
	f.press("chat/setup")
	f.see("Stheno-v3.2) · 4.9 GB")
	f.press("aisetup/model/1")
	f.press("aisetup/choose")
	f.see(m("ai_setup_done"))
	f.press("aisetup/close")
	f.unsee("Characters need an AI")
	f.until(func() bool {
		p := f.preferences
		return p.AIConfigured && p.Provider.Model == ai.Recommended(data.Ollama, false)[1].Name
	})
	f.fill(composerID, "Hello")
	f.send(tcell.KeyEnter, 0)
	f.see("Ahoy")

	f.settings("ai")
	f.see(m("ai_setup_change"))
	f.unsee(m("ai_setup_button"))
	f.press("settings/ai/erase")
	f.press("confirm/yes")
	f.until(func() bool { return e.is() == ai.EngineMissing && !f.preferences.AIConfigured })
}

func TestAISetupOffline(t *testing.T) {
	f, _ := startWithEngine(t, network.Offline, ai.EngineStopped)
	f.settings("ai")
	f.see(m("ai_setup_button"))
	f.press("settings/ai/setup")
	f.press("aisetup/local")
	f.press("aisetup/no")
	f.press("aisetup/choose")
	f.see("keeps Charshare from downloading")
	f.press("aisetup/network")
	f.see(m("tui_network_heading"))
	f.unsee(m("ai_setup_title"))

	f.do(func() { f.menu = nil; f.openAISetup() })
	f.press("aisetup/online")
	f.fill("aisetup/key", "secret")
	f.press("aisetup/terms")
	f.press("aisetup/connect")
	f.see(m("ai_setup_done"))
	f.until(func() bool {
		return f.preferences.Provider.Provider == data.OpenRouter && f.preferences.Provider.TOSAgreed
	})
}

func TestModelNames(t *testing.T) {
	for name, want := range map[string]string{
		"hf.co/bartowski/L3-8B-Stheno-v3.2-GGUF:Q4_K_M": "L3-8B-Stheno-v3.2",
		"llama3.2:latest": "llama3.2",
		"qwen3:8b":        "qwen3:8b",
	} {
		if got := shortModelName(name); got != want {
			t.Errorf("%s became %s", name, got)
		}
	}
}
