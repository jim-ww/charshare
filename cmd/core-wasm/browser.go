//go:build js && wasm

package main

import (
	"encoding/json/jsontext"
	"errors"
	"syscall/js"

	"charshare/core/jsonx"
	"charshare/core/store"
	"charshare/core/vault"
)

// await blocks the calling goroutine until a promise settles.
func await(promise js.Value) (js.Value, error) {
	type result struct {
		value js.Value
		err   error
	}
	settled := make(chan result, 1)
	resolve := js.FuncOf(func(_ js.Value, args []js.Value) any {
		settled <- result{value: args[0]}
		return nil
	})
	defer resolve.Release()
	reject := js.FuncOf(func(_ js.Value, args []js.Value) any {
		settled <- result{err: errors.New(js.Global().Get("String").Invoke(args[0]).String())}
		return nil
	})
	defer reject.Release()
	promise.Call("then", resolve, reject)
	r := <-settled
	return r.value, r.err
}

// browserStore uses the worker's IndexedDB functions.
type browserStore struct{ js js.Value }

func (s browserStore) Get(key string) ([]byte, error) {
	value, err := await(s.js.Call("get", key))
	if err != nil || value.IsUndefined() {
		return nil, err
	}
	return []byte(value.String()), nil
}

func (s browserStore) Keys() ([]string, error) {
	value, err := await(s.js.Call("keys"))
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, value.Length())
	for i := range value.Length() {
		keys = append(keys, value.Index(i).String())
	}
	return keys, nil
}

func (s browserStore) Write(batch store.Batch) error {
	put := map[string]jsontext.Value{}
	for key, data := range batch.Put {
		put[key] = data
	}
	documents, err := jsonx.Marshal(put)
	if err != nil {
		return err
	}
	remove := js.Global().Get("Array").New()
	for _, key := range batch.Delete {
		remove.Call("push", key)
	}
	_, err = await(s.js.Call("write", string(documents), remove))
	return err
}

// browserKDF uses WebCrypto, which is about ten times faster than Go in WASM.
// It only exists on HTTPS and localhost.
func browserKDF(passphrase string, salt []byte, iterations, size int) ([]byte, error) {
	if js.Global().Get("crypto").Get("subtle").IsUndefined() {
		return vault.NativeKDF(passphrase, salt, iterations, size)
	}
	saltArray := js.Global().Get("Uint8Array").New(len(salt))
	js.CopyBytesToJS(saltArray, salt)
	value, err := await(js.Global().Call("corePBKDF2", passphrase, saltArray, iterations, size))
	if err != nil {
		return nil, err
	}
	key := make([]byte, value.Length())
	js.CopyBytesToGo(key, value)
	return key, nil
}
