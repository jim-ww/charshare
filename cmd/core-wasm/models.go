//go:build js && wasm

package main

import (
	"context"
	"errors"
	"syscall/js"

	"charshare/core/ai"
	"charshare/core/data"
)

// browserEngine runs models in the browser, which needs no installation.
type browserEngine struct{ js js.Value }

// newEngine returns nil where the worker has none.
func newEngine() ai.Engine {
	if models := js.Global().Get("coreModels"); models.Truthy() {
		return browserEngine{models}
	}
	return nil
}

func (e browserEngine) Status(context.Context) (ai.EngineStatus, error) {
	status, err := await(e.js.Call("status"))
	if err != nil {
		return ai.EngineStatus{}, err
	}
	return ai.EngineStatus{
		Provider: data.Browser, State: ai.EngineReady,
		Slow: status.Get("slow").Bool(), Erasable: status.Get("erasable").Bool(),
	}, nil
}

func (browserEngine) Install(context.Context, func(ai.Progress)) error { return nil }

func (browserEngine) Start(context.Context) error {
	return errors.New("websites can't start programs")
}

func (browserEngine) Stop() {}

func (e browserEngine) Erase() error {
	_, err := await(e.js.Call("erase"))
	return err
}
