package ai

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"charshare/core/data"
	"charshare/core/network"
)

func config(f *fixture) data.ProviderConfig { return must(f.Data.Preferences()).Provider }

func TestDownload(t *testing.T) {
	f := newFixture(t, "ollama",
		`{"status":"pulling manifest"}`+"\n"+
			`{"status":"pulling a","digest":"a","total":100,"completed":40}`+"\n"+
			`{"status":"pulling a","digest":"a","total":100,"completed":100}`+"\n"+
			`{"status":"pulling b","digest":"b","total":10}`+"\n"+
			`{"status":"success"}`+"\n",
		`{"status":"pulling manifest"}`+"\n"+`{"error":"no space left on device"}`+"\n",
		`{"status":"pulling a","digest":"a","total":100,"completed":40}`+"\n")
	var got []Progress
	emit := func(p Progress) { got = append(got, p) }
	if err := f.Download(t.Context(), config(f), emit); err != nil {
		t.Fatal(err)
	}
	if want := []Progress{{40, 100}, {100, 100}, {100, 110}}; !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if sent := f.server.sent[0]; sent.path != "/api/pull" || sent.body["model"] != "m" {
		t.Errorf("sent %+v", sent)
	}
	for _, want := range []string{"no space left", "the download stopped"} {
		if err := f.Download(t.Context(), config(f), emit); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v instead of %s", err, want)
		}
	}
	// Ollama would download in spite of the setting.
	f.Network = network.NewPolicy(network.Settings{Mode: network.Offline})
	if err := f.Download(t.Context(), config(f), emit); !network.IsBlocked(err) || len(f.server.sent) != 3 {
		t.Errorf("got %v", err)
	}
}

func TestModels(t *testing.T) {
	tags := func(_ context.Context, r Request) (*Response, error) {
		if r.Method != http.MethodGet || r.URL != "http://x/api/tags" {
			t.Errorf("asked %+v", r)
		}
		return answer(`{"models":[{"name":"a"},{"name":"b"}]}`), nil
	}
	c := data.ProviderConfig{Provider: data.Ollama, BaseURL: "http://x/"}
	if got, err := (&AI{Fetch: tags}).Models(t.Context(), c); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("got %v, %v", got, err)
	}
	other := func(context.Context, Request) (*Response, error) { return answer(`<html>`), nil }
	if _, err := (&AI{Fetch: other}).Models(t.Context(), c); ProblemOf(err) != WrongAddress {
		t.Errorf("got %v", err)
	}
	if _, err := (&AI{}).Models(t.Context(), data.ProviderConfig{Provider: data.OpenRouter}); err == nil {
		t.Error("listed the models of a provider without any")
	}
}

type body struct{ *strings.Reader }

func (body) Close() error { return nil }

func answer(text string) *Response {
	return &Response{Status: 200, Body: body{strings.NewReader(text)}}
}

// fakeEngine counts how often it was started.
type fakeEngine struct {
	Engine
	provider data.Provider
	missing  bool
	starts   int
}

func (e *fakeEngine) Status(context.Context) (EngineStatus, error) {
	return EngineStatus{Provider: e.provider}, nil
}

func (e *fakeEngine) Start(context.Context) error {
	if e.starts++; e.missing {
		return errors.New("not installed")
	}
	return nil
}

func TestStarting(t *testing.T) {
	refused := &url.Error{Op: "Post", URL: "x", Err: errors.New("connection refused")}
	for _, test := range []struct {
		address string
		err     error
		missing bool
		starts  int
		works   bool
	}{
		{"http://localhost:11434/api/chat", refused, false, 1, true},
		{"http://localhost:11434/api/chat", refused, true, 1, false},
		{"http://localhost:114340/api/chat", refused, false, 0, false},
		{"http://192.168.0.2:11434/api/chat", refused, false, 0, false},
		{"http://localhost:11434/api/chat", &network.BlockedError{}, false, 0, false},
		{"http://localhost:11434/api/chat", nil, false, 0, true},
	} {
		engine := &fakeEngine{missing: test.missing}
		fetch := Starting(engine, func(context.Context, Request) (*Response, error) {
			if test.err != nil && (engine.starts == 0 || engine.missing) {
				return nil, test.err
			}
			return answer("{}"), nil
		})
		if _, err := fetch(t.Context(), Request{URL: test.address}); (err == nil) != test.works || engine.starts != test.starts {
			t.Errorf("%+v: started %d times, %v", test, engine.starts, err)
		}
	}
}

func TestNeedsSetup(t *testing.T) {
	asked := 0
	answers := false
	setup := func(engine data.Provider, patch string, provider data.Provider) bool {
		t.Helper()
		f := newFixture(t, "ollama")
		f.Fetch = func(context.Context, Request) (*Response, error) {
			if asked++; !answers {
				return nil, errors.New("nothing there")
			}
			return answer("{}"), nil
		}
		f.Engine = &fakeEngine{provider: engine}
		must(f.Data.SwitchProvider(provider))
		usual, _ := data.DefaultPreferences().ProviderConfigs.Get(string(provider))
		f.set(t, "baseUrl", `"`+usual.BaseURL+`"`)
		f.set(t, "model", `"`+usual.Model+`"`)
		f.set(t, "apiKey", `""`)
		if name, value, ok := strings.Cut(patch, "="); ok {
			f.set(t, name, value)
		}
		asked = 0
		return must(f.NeedsSetup(t.Context()))
	}
	if !setup(data.Ollama, "", data.Ollama) || asked != 1 {
		t.Error("found an AI")
	}
	if !setup(data.Browser, "", data.Ollama) || asked != 0 {
		t.Error("a page looked for Ollama")
	}
	if setup(data.Ollama, `model="mine"`, data.Ollama) || asked != 0 {
		t.Error("the user has chosen a model")
	}
	if !setup(data.Ollama, "", data.OpenRouter) || !setup(data.Ollama, `apiKey="k"`, data.OpenRouter) {
		t.Error("the terms weren't agreed to")
	}
	answers = true
	if setup(data.Ollama, "", data.Ollama) || setup(data.Browser, "", data.Browser) {
		t.Error("didn't find the AI")
	}
}

func TestFoundAIIsRemembered(t *testing.T) {
	f := newFixture(t, "ollama")
	f.Engine = &fakeEngine{provider: data.Ollama}
	f.Fetch = func(context.Context, Request) (*Response, error) { return answer("{}"), nil }
	usual, _ := data.DefaultPreferences().ProviderConfigs.Get(string(data.Ollama))
	f.set(t, "baseUrl", `"`+usual.BaseURL+`"`)
	f.set(t, "model", `"`+usual.Model+`"`)
	if must(f.NeedsSetup(t.Context())) || !must(f.Data.Preferences()).AIConfigured {
		t.Error("forgot the AI that was found")
	}
}

func TestWorked(t *testing.T) {
	f := newFixture(t, "ollama")
	f.Fetch = func(context.Context, Request) (*Response, error) { return nil, errors.New("nothing there") }
	f.Engine = &fakeEngine{provider: data.Ollama}
	if err := f.Worked(); err != nil {
		t.Fatal(err)
	}
	if must(f.NeedsSetup(t.Context())) {
		t.Error("forgot that an AI has worked")
	}
	must(f.Data.SwitchProvider(data.Browser))
	if !must(f.NeedsSetup(t.Context())) {
		t.Error("found the AI of a browser outside of one")
	}
}
