package api

import (
	"context"
	"io"
	"strings"
	"testing"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/store"
	"charshare/core/vault"
)

// browserEngine is the one of a browser with or without a GPU.
type browserEngine struct {
	ai.Engine
	slow bool
}

func (e browserEngine) Status(context.Context) (ai.EngineStatus, error) {
	return ai.EngineStatus{Provider: data.Browser, State: ai.EngineReady, Slow: e.slow}, nil
}

func TestRecommendedModels(t *testing.T) {
	for slow, want := range map[bool]string{false: "Stheno", true: "Llama-3.2-3B"} {
		c := New(Platform{
			OpenStore: func() (store.Store, error) { return store.OpenFile(t.TempDir()) },
			KDF:       vault.NativeKDF,
			Network:   network.NewPolicy(network.Settings{}),
			Engine:    browserEngine{slow: slow},
			FetchAI: func(context.Context, ai.Request) (*ai.Response, error) {
				return &ai.Response{Status: 200, Body: io.NopCloser(strings.NewReader(`{"models":[]}`))}, nil
			},
		})
		out, err := c.call("ai.models", []byte(`{"provider":"browser"}`))
		_, recommended, _ := strings.Cut(string(out), `"recommended":[`)
		first, _, _ := strings.Cut(recommended, "}")
		if err != nil || !strings.Contains(first, want) {
			t.Errorf("slow %v: got %s, %v", slow, out, err)
		}
	}
}
