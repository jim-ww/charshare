//go:build !js

package ai

import (
	"bytes"
	"cmp"
	"context"
	"net/http"
)

// HTTPFetch sends requests with a regular HTTP client.
func HTTPFetch(client *http.Client) Fetch {
	return func(ctx context.Context, r Request) (*Response, error) {
		request, err := http.NewRequestWithContext(ctx, cmp.Or(r.Method, http.MethodPost), r.URL, bytes.NewReader(r.Body))
		if err != nil {
			return nil, err
		}
		for name, value := range r.Header {
			request.Header.Set(name, value)
		}
		response, err := client.Do(request)
		if err != nil {
			return nil, err
		}
		return &Response{Status: response.StatusCode, Body: response.Body}, nil
	}
}
