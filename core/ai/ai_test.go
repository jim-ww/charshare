package ai

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/network"
	"charshare/core/store"
	"charshare/core/tokens"
	"charshare/core/vault"
)

type sent struct {
	path, authorization string
	body                map[string]any
	messages            []Message
}

func (s sent) conversation() string {
	var parts []string
	for _, m := range s.messages[1:] {
		parts = append(parts, m.Role+": "+m.Content)
	}
	return strings.Join(parts, " | ")
}

// server is a language model that gives the replies in order. A reply is the
// raw text of the response.
type server struct {
	*httptest.Server
	replies []string
	hang    bool // after sending the reply
	sent    []sent
}

type fixture struct {
	*AI
	server *server
	chat   *data.Chat
	events []Event
}

func (f *fixture) emit(e Event) { f.events = append(f.events, e) }

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func newFixture(t *testing.T, provider string, replies ...string) *fixture {
	t.Helper()
	s := &server{replies: replies}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		var typed struct {
			Messages []Message `json:"messages"`
		}
		if jsonx.Unmarshal(raw, &body) != nil || jsonx.Unmarshal(raw, &typed) != nil {
			t.Errorf("invalid request: %s", raw)
		}
		s.sent = append(s.sent, sent{r.URL.Path, r.Header.Get("Authorization"), body, typed.Messages})
		reply := s.replies[min(len(s.sent), len(s.replies))-1]
		if status, message, ok := strings.Cut(reply, "!"); ok && len(status) == 3 {
			var code int
			fmt.Sscan(status, &code)
			http.Error(w, message, code)
			return
		}
		for part := range strings.SplitSeq(reply, "‖") { // may split a line or a character
			io.WriteString(w, part)
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
		if s.hang {
			<-r.Context().Done()
		}
	}))
	t.Cleanup(s.Close)

	files := must(store.OpenFile(t.TempDir()))
	t.Cleanup(func() { files.Close() })
	d := data.New(must(vault.Open(files, vault.NativeKDF)))
	must(d.SwitchProvider(data.Provider(provider)))
	settings := fmt.Sprintf(`{"baseUrl": %q, "apiKey": "key", "model": "m", "context_size": 0}`, s.URL+"/")
	var patch jsonx.Map[jsontext.Value]
	if err := jsonx.Unmarshal([]byte(settings), &patch); err != nil {
		t.Fatal(err)
	}
	must(d.UpdateProvider(patch))
	policy := network.NewPolicy(network.Settings{Mode: network.Offline})
	return &fixture{
		AI: &AI{Data: d, Fetch: HTTPFetch(policy.Client(network.AI))}, server: s,
		chat: must(d.CreateChat("c", "Chat", "")),
	}
}

func (f *fixture) set(t *testing.T, name, value string) {
	t.Helper()
	var patch jsonx.Map[jsontext.Value]
	patch.Set(name, jsontext.Value(value))
	must(f.Data.UpdateProvider(patch))
}

func (f *fixture) say(role data.Role, text string) data.Message {
	_, m, err := f.Data.AddMessage(f.chat.ID, role, text)
	return must(m, err)
}

func (f *fixture) expect(t *testing.T, want string) []data.Message {
	t.Helper()
	path := must(f.Data.Chat(f.chat.ID)).ActivePath()
	var got []string
	for _, m := range path {
		got = append(got, m.Content)
	}
	if strings.Join(got, ",") != want {
		t.Errorf("chat is %q, want %q", got, want)
	}
	return path
}

func ollama(finish string, parts ...string) string {
	var out strings.Builder
	for _, p := range parts {
		fmt.Fprintf(&out, `{"message":{"role":"assistant","content":%s},"done":false}`+"\n‖", must(jsonx.Marshal(p)))
	}
	fmt.Fprintf(&out, `{"message":{"content":""},"done":true,"done_reason":%q}`+"\n", finish)
	return out.String()
}

func openAI(finish string, parts ...string) string {
	out := ": keep-alive\n\n"
	for _, p := range parts {
		out += fmt.Sprintf(`data: {"choices":[{"delta":{"content":%s},"finish_reason":null}]}`+"\n\n‖", must(jsonx.Marshal(p)))
	}
	return out + fmt.Sprintf(`data: {"choices":[{"delta":{},"finish_reason":%q}]}`+"\n\ndata: [DONE]\n\n", finish)
}

var aria = Character{SystemPrompt: "Stay calm.", Personality: "Aloof.", Scenario: "A library.", ExampleDialogues: []string{"a", "b"}}

func TestSend(t *testing.T) {
	for provider, reply := range map[string]string{
		"ollama":            ollama("stop", "Hel", "lo 👋"),
		"openai_compatible": strings.ReplaceAll(openAI("stop", "Hel", "lo 👋"), "\n", "\r\n"),
	} {
		t.Run(provider, func(t *testing.T) {
			f := newFixture(t, provider, reply)
			f.say(data.RoleUser, "Hi")
			f.say(data.RoleCharacter, "Yes?")
			if err := f.Send(t.Context(), f.chat.ID, aria, "How are you?", f.emit); err != nil {
				t.Fatal(err)
			}
			path := f.expect(t, "Hi,Yes?,How are you?,Hello 👋")
			if path[3].Role != data.RoleCharacter {
				t.Errorf("reply is from %s", path[3].Role)
			}
			if got := f.server.sent[0].conversation(); got != "user: Hi | assistant: Yes? | user: How are you?" {
				t.Errorf("sent %q", got)
			}
			id := path[3].ID
			want := []Event{{id, ""}, {id, "Hel"}, {id, "Hello 👋"}}
			if fmt.Sprint(f.events) != fmt.Sprint(want) {
				t.Errorf("events %v, want %v", f.events, want)
			}
		})
	}
}

func TestSystemPrompt(t *testing.T) {
	f := newFixture(t, "ollama", ollama("stop", "x"))
	persona := must(f.Data.CreatePersona("Bob", "A detective."))
	chat := must(f.Data.CreateChat("c", "Chat", persona.ID))
	want := "<SystemPrompt>\nStay calm.\n</SystemPrompt>\n\n<Personality>\nAloof.\n</Personality>\n\n" +
		"<Scenario>\nA library.\n</Scenario>\n\n<ExampleDialogues>\na\n---\nb\n</ExampleDialogues>\n\n" +
		"<UserPersona>\nA detective.\n</UserPersona>\n\n" + outOfCharacterRule
	if got := f.systemPrompt(chat, aria); got != want {
		t.Errorf("got %s", got)
	}
	if got := f.systemPrompt(f.chat, Character{}); got != "<SystemPrompt>\n"+DefaultSystemPrompt+"\n</SystemPrompt>\n\n"+outOfCharacterRule {
		t.Errorf("empty character: %s", got)
	}

	if text := must(f.Draft(t.Context(), chat.ID, aria)); text != "x" {
		t.Errorf("draft is %q", text)
	}
	prompt := f.server.sent[0].messages[0].Content
	for _, hidden := range []string{"Stay calm", "Aloof", "Bob"} {
		if strings.Contains(prompt, hidden) {
			t.Errorf("draft prompt contains %q", hidden)
		}
	}
	for _, shown := range []string{"A library.", "A detective.", "never write {{char}}'s dialogue"} {
		if !strings.Contains(prompt, shown) {
			t.Errorf("draft prompt lacks %q", shown)
		}
	}
	if len(must(f.Data.Chat(chat.ID)).Messages) != 0 {
		t.Error("draft was added to the chat")
	}
}

func TestContinueRegenerateResendExtend(t *testing.T) {
	f := newFixture(t, "ollama", ollama("stop", "one"), ollama("stop", "two"), ollama("stop", "three"), ollama("stop", "four"), ollama("stop", "five"), ollama("stop", "+"))
	check := func(err error, chat, request string) []data.Message {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if got := f.server.sent[len(f.server.sent)-1].conversation(); got != request {
			t.Errorf("sent %q, want %q", got, request)
		}
		return f.expect(t, chat)
	}
	ctx, id := t.Context(), f.chat.ID
	check(f.Continue(ctx, id, aria, f.emit), "one", "")
	path := check(f.Send(ctx, id, aria, "Q", f.emit), "one,Q,two", "assistant: one | user: Q")
	question, two := path[1].ID, path[2].ID
	f.say(data.RoleUser, "later")
	check(f.Regenerate(ctx, id, two, aria, f.emit), "one,Q,three", "assistant: one | user: Q")
	check(f.Resend(ctx, id, question, "Q", aria, f.emit), "one,Q,four", "assistant: one | user: Q")
	path = check(f.Resend(ctx, id, question, "Q2", aria, f.emit), "one,Q2,five", "assistant: one | user: Q2")
	check(f.Extend(ctx, id, path[2].ID, aria, f.emit), "one,Q2,five+",
		"assistant: one | user: Q2 | assistant: five | user: "+continueInstruction)
	if last := f.events[len(f.events)-1]; last != (Event{path[2].ID, "five+"}) {
		t.Errorf("last event %v", last)
	}
	must(f.Data.SwitchBranch(id, question))
	must(f.Data.SwitchBranch(id, two))
	f.expect(t, "one,Q,two,later")

	for _, err := range []error{
		f.Regenerate(ctx, id, path[2].ID, aria, f.emit), f.Extend(ctx, id, "?", aria, f.emit), f.Send(ctx, "?", aria, "x", f.emit),
	} {
		if err == nil {
			t.Error("no error for a message that isn't shown")
		}
	}
}

func TestRequestBody(t *testing.T) {
	f := newFixture(t, "ollama", ollama("stop", "x"))
	f.set(t, "keep_alive_minutes", "1.5")
	must(f.Draft(t.Context(), f.chat.ID, aria))
	f.set(t, "disable_thinking", "false")
	must(f.Draft(t.Context(), f.chat.ID, aria))
	first, second := f.server.sent[0], f.server.sent[1]
	options := first.body["options"].(map[string]any)
	if first.path != "/api/chat" || first.authorization != "" || first.body["keep_alive"] != "1.5m" || first.body["think"] != false ||
		first.body["stream"] != true || options["num_predict"] != 512.0 || options["repeat_penalty"] != 1.1 || options["num_ctx"] != 0.0 {
		t.Errorf("sent %+v", first)
	}
	if _, ok := second.body["think"]; ok {
		t.Error("asked not to think")
	}

	for provider, want := range map[data.Provider]string{
		data.OpenRouter:       "https://openrouter.ai/api/v1/chat/completions map[effort:none] 1 Bearer k",
		data.HuggingFace:      "https://router.huggingface.co/v1/chat/completions <nil> <nil> Bearer k",
		data.OpenAICompatible: "http://host/v1/chat/completions <nil> <nil> Bearer k",
	} {
		c := data.ProviderConfig{Provider: provider, APIKey: "k", BaseURL: "http://host/v1/", DisableThinking: true}
		c.RepetitionPenalty = 1
		_, r, err := buildRequest(c, nil)
		var body map[string]any
		if err != nil || jsonx.Unmarshal(r.Body, &body) != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(r.URL, " ", body["reasoning"], " ", body["repetition_penalty"], " ", r.Header["Authorization"]); got != want {
			t.Errorf("%s: %s, want %s", provider, got, want)
		}
	}
	if _, r, _ := buildRequest(data.ProviderConfig{Provider: data.OpenAICompatible}, nil); r.Header["Authorization"] != "" {
		t.Error("sent an empty key")
	}
}

func TestContinuesCutOffReplies(t *testing.T) {
	f := newFixture(t, "openai_compatible", openAI("length", "Her thumb pau"), openAI("stop", "ses."))
	if err := f.Send(t.Context(), f.chat.ID, aria, "Q", f.emit); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "Q,Her thumb pauses.")
	if got := f.server.sent[1].conversation(); got != "user: Q | assistant: Her thumb pau | user: "+continueInstruction {
		t.Errorf("sent %q", got)
	}

	f = newFixture(t, "ollama", ollama("length", "x"))
	if text := must(f.Draft(t.Context(), f.chat.ID, aria)); text != "xxxx" {
		t.Errorf("got %q", text)
	}
}

func TestErrors(t *testing.T) {
	for name, c := range map[string]struct{ reply, want string }{
		"status":         {"401!bad key", "OpenAI-compatible request failed: 401 bad key"},
		"during reply":   {`data: {"error":{"code":502,"message":"overloaded"},"choices":[]}` + "\n", "OpenAI-compatible request failed: overloaded"},
		"as text":        {`{"error":"model not found"}`, "OpenAI-compatible request failed: model not found"},
		"thinking first": {`data: {"choices":[{"delta":{"content":"<think>hm"}}]}` + "\n" + `data: {"error":{"message":"overloaded"}}` + "\n", "OpenAI-compatible request failed: overloaded"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "openai_compatible", c.reply)
			err := f.Send(t.Context(), f.chat.ID, aria, "Q", f.emit)
			if err == nil || err.Error() != c.want {
				t.Errorf("error is %v, want %s", err, c.want)
			}
			f.expect(t, "Q") // without an empty reply
			message := f.say(data.RoleCharacter, "old")
			if f.Extend(t.Context(), f.chat.ID, message.ID, aria, f.emit) == nil {
				t.Error("no error when extending")
			}
			f.expect(t, "Q,old")
		})
	}

	f := newFixture(t, "ollama", ollama("stop", "x"))
	f.server.Close()
	if err := f.Send(t.Context(), f.chat.ID, aria, "Q", f.emit); err == nil || !strings.HasPrefix(err.Error(), "Ollama request failed: ") {
		t.Errorf("error is %v", err)
	}
	f.expect(t, "Q")
}

func TestKeepsPartialReplies(t *testing.T) {
	partial := `{"message":{"content":"Hel"}}` + "\n"
	stop := func(t *testing.T, f *fixture) (context.Context, func(Event)) {
		ctx, cancel := context.WithCancel(t.Context())
		return ctx, func(e Event) {
			if e.Content != "" {
				cancel()
			}
		}
	}
	plain := func(t *testing.T, f *fixture) (context.Context, func(Event)) { return t.Context(), f.emit }
	for name, c := range map[string]struct {
		reply string
		hang  bool
		setup func(*testing.T, *fixture) (context.Context, func(Event))
	}{
		"stopped by the user": {partial, true, stop},
		"error":               {partial + `{"error":"out of memory"}` + "\n", false, plain},
		"timeout": {partial, true, func(t *testing.T, f *fixture) (context.Context, func(Event)) {
			f.set(t, "request_timeout_seconds", "0.2")
			return t.Context(), f.emit
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "ollama", c.reply)
			f.server.hang = c.hang
			ctx, emit := c.setup(t, f)
			if err := f.Send(ctx, f.chat.ID, aria, "Q", emit); err != nil {
				t.Error(err)
			}
			f.expect(t, "Q,Hel")
		})
	}
}

func TestStopsBeforeReply(t *testing.T) {
	f := newFixture(t, "ollama", "")
	f.server.hang = true
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if err := f.Send(ctx, f.chat.ID, aria, "Q", f.emit); !errors.Is(err, context.Canceled) {
		t.Errorf("error is %v", err)
	}
	f.expect(t, "Q")

	f.set(t, "request_timeout_seconds", "0.05")
	if err := f.Send(t.Context(), f.chat.ID, aria, "R", f.emit); err == nil || err.Error() != "Ollama took longer than the request timeout of 50ms" {
		t.Errorf("error is %v", err)
	}
}

func TestChatDeletedDuringReply(t *testing.T) {
	f := newFixture(t, "ollama", ollama("stop", "a", "b"))
	err := f.Send(t.Context(), f.chat.ID, aria, "Q", func(e Event) {
		if e.Content == "a" {
			f.Data.DeleteChat(f.chat.ID)
		}
	})
	if chats, _, _ := f.Data.Chats(); err != nil || len(chats) != 0 {
		t.Errorf("error %v, %d chats", err, len(chats))
	}
}

func TestNetworkMode(t *testing.T) {
	f := newFixture(t, "openai_compatible", openAI("stop", "x"))
	f.set(t, "baseUrl", `"https://example.com/v1"`)
	if err := f.Send(t.Context(), f.chat.ID, aria, "Q", f.emit); !network.IsBlocked(err) {
		t.Errorf("error is %v", err)
	}
}

func TestStripThinking(t *testing.T) {
	for in, want := range map[string]string{
		"Hello <b>": "Hello <b>", "<think>a\nb</think>Hi": "Hi", "<THINK:x>a</think:x>Hi<think>b</think>!": "Hi!",
		"Hi <think>unfinished": "Hi ", "<think>a</thi": "", "1 < 2": "1 < 2",
	} {
		if got := stripThinking(in); got != want {
			t.Errorf("stripThinking(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFitToContext(t *testing.T) {
	a, b := strings.Repeat("one two ", 50), strings.Repeat("three four ", 50)
	messages := []Message{{"system", "Be nice."}, {"user", a}, {"assistant", b}, {"user", "newest"}}
	total := 0
	for _, m := range messages {
		total += tokens.Count(m.Content)
	}
	fit := func(size, reserved float64) []Message { return fitToContext(messages, size, reserved) }
	if got := fit(0, 512); len(got) != 4 {
		t.Error("trimmed without a limit")
	}
	if got := fit(4000, 512); fmt.Sprint(got) != fmt.Sprint(messages) {
		t.Error("trimmed though it fits")
	}
	for size := 10.0; size < 400; size += 7 {
		got := fit(size, 5)
		count := 0
		for _, m := range got {
			count += tokens.Count(m.Content)
		}
		last := len(got) - 1
		if got[0] != messages[0] || got[last] != messages[3] {
			t.Fatalf("size %v: lost the first or last message", size)
		}
		if len(got) > 2 && (count > int(size) || got[1].Content == "" || !strings.HasSuffix(messages[3-(last-1)].Content, got[1].Content)) {
			t.Errorf("size %v: %d tokens, %q", size, count, got[1].Content)
		}
	}
	if messages[1].Content != a || messages[2].Content != b {
		t.Error("changed the input")
	}
	if got := fitToContext(nil, 10, 0); len(got) != 0 {
		t.Error("no messages")
	}
	if got := fit(1, 5); len(got) != 2 {
		t.Errorf("%d messages left", len(got))
	}
}

func TestField(t *testing.T) {
	f := newFixture(t, "ollama", ollama("stop", " A wanderer.\n"), ollama("stop", "Fantasy, invented, romantic"))
	card := Card{Name: "Aria", Tags: []string{"fluff"}, Personality: "dry", AlternateGreetings: []string{"*waves*", "Hm."}}
	if text := must(f.Field(t.Context(), "personality", card, " Be brief. ")); text != "A wanderer." {
		t.Errorf("got %q", text)
	}
	prompt := f.server.sent[0].messages[0].Content
	for _, part := range []string{
		`Generate the "Personality" field.`, "Name: Aria\nTags: fluff\nAlternate greetings:\n- *waves*\n- Hm.\n\n",
		"This field's current content", "told otherwise): dry", "Additional instructions from the user: Be brief.\n",
	} {
		if !strings.Contains(prompt, part) {
			t.Errorf("prompt lacks %q: %s", part, prompt)
		}
	}
	if strings.Contains(prompt, "only tags you may pick") || strings.Contains(prompt, "\n\n\n") {
		t.Errorf("prompt: %s", prompt)
	}
	if text := must(f.Field(t.Context(), "tags", card, "")); text != "fantasy,romantic" {
		t.Errorf("got %q", text)
	}
	prompt = f.server.sent[1].messages[0].Content
	if !strings.Contains(prompt, "only tags you may pick from: smut, female") || !strings.Contains(prompt, "don't repeat them): fluff") {
		t.Errorf("prompt: %s", prompt)
	}
	if _, err := f.Field(t.Context(), "id", card, ""); err == nil {
		t.Error("generated an unknown field")
	}
}

func TestExtendWithinWords(t *testing.T) {
	for _, c := range []struct{ text, sent, added, want string }{
		{"a cup of tea for", "a cup of tea", "for pouring.", "a cup of tea for pouring."},
		{"a cup of tea for", "a cup of tea", " for pouring.", "a cup of tea for pouring."},
		{"a cup of te", "a cup of", "tea.", "a cup of tea."},
		{"a cup of tea ", "a cup of tea", "for me", "a cup of tea for me"},
		{"She stops, tir", "She stops,", "tired.", "She stops, tired."},
		{"She stops", "She", ", tired.", "She, tired."},
		{"She stops.", "She stops.", "Then she goes.", "She stops. Then she goes."},
		{"\"Stop.\"", "\"Stop.\"", "She goes.", "\"Stop.\" She goes."},
		{"She says \"", "She says \"", "Go!", "She says \"Go!"},
		{"One.\n\nTw", "One.", "Two.", "One.\n\nTwo."},
		{"お茶を", "お茶を", "飲む。", "お茶を飲む。"},
		{"Hel", "Hel", "lo", "Hello"},
	} {
		f := newFixture(t, "ollama", ollama("stop", c.added))
		message := f.say(data.RoleCharacter, c.text)
		if err := f.Extend(t.Context(), f.chat.ID, message.ID, aria, f.emit); err != nil {
			t.Fatal(err)
		}
		if got := f.server.sent[0].conversation(); got != "assistant: "+c.sent+" | user: "+continueInstruction {
			t.Errorf("%q: sent %q", c.text, got)
		}
		chat := must(f.Data.Chat(f.chat.ID))
		if got := chat.ActivePath()[0].Content; got != c.want {
			t.Errorf("%q and %q became %q", c.text, c.added, got)
		}
	}
}
