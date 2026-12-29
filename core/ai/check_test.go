package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charshare/core/data"
	"charshare/core/network"
)

func TestCheck(t *testing.T) {
	status, reply, path, body := 200, "", "", ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(raw)
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	defer server.Close()
	policy := network.NewPolicy(network.Settings{Mode: network.Offline})
	a := &AI{Fetch: HTTPFetch(policy.Client(network.AI))}
	const answer = `data: {"choices":[{"delta":{"content":"H"}}]}` + "\n\ndata: [DONE]\n\n"
	for _, test := range []struct {
		provider data.Provider
		status   int
		reply    string
		want     Problem
	}{
		{data.Ollama, 200, `{"details":{}}`, ""},
		{data.Ollama, 200, ` `, WrongAddress},
		{data.Ollama, 200, `<html>`, WrongAddress},
		{data.Ollama, 404, `{"error":"model 'm' not found"}`, NoModel},
		{data.Ollama, 404, `404 page not found`, WrongAddress},
		{data.OpenAICompatible, 200, answer, ""},
		{data.OpenAICompatible, 200, `<html>`, WrongAddress},
		{data.OpenAICompatible, 200, `data: {"error":{"message":"No such model"}}`, NoModel},
		{data.OpenAICompatible, 401, `{"error":"bad key"}`, Unauthorized},
		{data.OpenAICompatible, 403, `the model is private`, Unauthorized},
		{data.OpenAICompatible, 400, `{"error":"m is not a valid model ID"}`, NoModel},
		{data.OpenAICompatible, 400, `This model's maximum context length is 4096 tokens`, OtherProblem},
		{data.OpenAICompatible, 404, `The model "m" does not exist`, NoModel},
		{data.OpenAICompatible, 404, `nothing here`, WrongAddress},
		{data.OpenAICompatible, 500, `the model crashed`, OtherProblem},
	} {
		status, reply = test.status, test.reply
		err := a.Check(t.Context(), data.ProviderConfig{Provider: test.provider, BaseURL: server.URL, Model: "m"})
		var got Problem
		if problem, ok := errors.AsType[*CheckError](err); ok {
			got = problem.Problem
		}
		if got != test.want || (err == nil) != (test.want == "") {
			t.Errorf("%s %d %q: got %q, %v", test.provider, test.status, test.reply, got, err)
		}
		if want := map[data.Provider]string{data.Ollama: "/api/show", data.OpenAICompatible: "/chat/completions"}[test.provider]; path != want {
			t.Errorf("asked %s with %s", path, body)
		}
	}

	err := a.Check(t.Context(), data.ProviderConfig{Provider: data.OpenRouter, Model: "m"})
	if !network.IsBlocked(err) {
		t.Errorf("offline: %v", err)
	}
	server.Close()
	err = a.Check(t.Context(), data.ProviderConfig{Provider: data.Ollama, BaseURL: server.URL})
	if problem, ok := errors.AsType[*CheckError](err); !ok || problem.Problem != Unreachable || network.IsBlocked(err) {
		t.Errorf("closed: %v", err)
	}
}

func TestReplyFromAnotherServer(t *testing.T) {
	reply := "<html>welcome</html>"
	fetch := func(context.Context, Request) (*Response, error) {
		return &Response{Status: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	}
	ask := func() error {
		_, _, err := request(t.Context(), fetch, data.ProviderConfig{Provider: data.OpenAICompatible, BaseURL: "http://localhost", Model: "m"}, []Message{{"user", "Hi"}}, func(string) {})
		return err
	}
	if err := ask(); err == nil || ProblemOf(err) != WrongAddress {
		t.Errorf("got %v", err)
	}
	reply = `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`
	if err := ask(); err != nil {
		t.Errorf("an empty reply: %v", err)
	}
}
