//go:build js && wasm

package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"strings"
	"syscall/js"

	"charshare/core/ai"
)

// browserFetch uses fetch directly, as net/http would add a lot to the
// download.
func browserFetch(ctx context.Context, r ai.Request) (*ai.Response, error) {
	global := js.Global()
	controller := global.Get("AbortController").New()
	stop := context.AfterFunc(ctx, func() { controller.Call("abort") })

	headers := global.Get("Object").New()
	for name, value := range r.Header {
		headers.Set(name, value)
	}
	options := global.Get("Object").New()
	options.Set("method", cmp.Or(r.Method, "POST"))
	options.Set("headers", headers)
	if len(r.Body) > 0 { // which GET requests mustn't have
		options.Set("body", string(r.Body))
	}
	options.Set("signal", controller.Get("signal"))
	answering := global
	if strings.HasPrefix(r.URL, ai.BrowserScheme) {
		if answering = global.Get("coreModels"); !answering.Truthy() {
			stop()
			return nil, errors.New("models can't run here")
		}
	}
	response, err := await(answering.Call("fetch", r.URL, options))
	if err != nil {
		stop()
		return nil, err
	}
	body := &browserBody{stop: stop, controller: controller}
	if stream := response.Get("body"); stream.Truthy() {
		body.reader = stream.Call("getReader")
	}
	return &ai.Response{Status: response.Get("status").Int(), Body: body}, nil
}

type browserBody struct {
	reader     js.Value // undefined if there is no body
	controller js.Value
	stop       func() bool
	rest       []byte
}

func (b *browserBody) Read(p []byte) (int, error) {
	for len(b.rest) == 0 {
		if b.reader.IsUndefined() {
			return 0, io.EOF
		}
		result, err := await(b.reader.Call("read"))
		if err != nil {
			return 0, err
		}
		if result.Get("done").Bool() {
			return 0, io.EOF
		}
		value := result.Get("value")
		b.rest = make([]byte, value.Length())
		js.CopyBytesToGo(b.rest, value)
	}
	n := copy(p, b.rest)
	b.rest = b.rest[n:]
	return n, nil
}

func (b *browserBody) Close() error {
	b.stop()
	b.controller.Call("abort") // drops the connection if there's more to come
	return nil
}
