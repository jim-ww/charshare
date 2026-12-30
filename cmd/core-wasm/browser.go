//go:build js && wasm

package main

import (
	"errors"
	"syscall/js"

	"charshare/core/store"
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
	array := js.Global().Get("Array")
	put, remove, expect := array.New(), array.New(), array.New()
	for key, data := range batch.Put {
		put.Call("push", array.Call("of", key, string(data)))
	}
	for _, key := range batch.Delete {
		remove.Call("push", key)
	}
	for key, data := range batch.Expect {
		stored := js.Undefined()
		if data != nil {
			stored = js.ValueOf(string(data))
		}
		expect.Call("push", array.Call("of", key, stored))
	}
	written, err := await(s.js.Call("write", put, remove, expect))
	if err == nil && !written.Bool() {
		return store.ErrChanged
	}
	return err
}

// hasWebCrypto is only true on HTTPS and localhost.
func hasWebCrypto() bool {
	crypto := js.Global().Get("crypto")
	return crypto.Truthy() && crypto.Get("subtle").Truthy()
}

// browserKDF uses WebCrypto, which is about ten times faster than Go in WASM.
func browserKDF(passphrase string, salt []byte, iterations, size int) ([]byte, error) {
	return awaitBytes(js.Global().Get("coreCrypto").Call("pbkdf2", passphrase, toJS(salt), iterations, size))
}

// browserGCM uses WebCrypto as well.
type browserGCM struct{}

func (browserGCM) Seal(key, nonce, plain []byte) ([]byte, error) {
	return awaitBytes(js.Global().Get("coreCrypto").Call("seal", toJS(key), toJS(nonce), toJS(plain)))
}

func (browserGCM) Open(key, nonce, sealed []byte) ([]byte, error) {
	plain, err := awaitBytes(js.Global().Get("coreCrypto").Call("open", toJS(key), toJS(nonce), toJS(sealed)))
	if err != nil {
		return nil, errDecrypt // browsers don't say more
	}
	return plain, nil
}

var errDecrypt = errors.New("could not decrypt, the data is damaged")

func toJS(data []byte) js.Value {
	array := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(array, data)
	return array
}

func awaitBytes(promise js.Value) ([]byte, error) {
	value, err := await(promise)
	if err != nil {
		return nil, err
	}
	data := make([]byte, value.Length())
	js.CopyBytesToGo(data, value)
	return data, nil
}
