package card

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const siteSystem = `
<Aria's Persona>Name=("Aria")
Aria remembers Sam fondly.
</Aria's Persona>
<Scenario>Sam and Aria meet at a station.</Scenario>
<UserPersona>he/him</UserPersona>
<example_dialogs>
Sam: Hello there.
Aria: "Hello Sam. Not Samuel?"


Sam: Nice weather.
</example_dialogs>`

func siteBody(messages ...string) []byte {
	type message struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	var out struct {
		Messages []message `json:"messages"`
	}
	for i := 0; i < len(messages); i += 2 {
		out.Messages = append(out.Messages, message{messages[i], messages[i+1]})
	}
	body, _ := json.Marshal(out)
	return body
}

func TestSiteChat(t *testing.T) {
	got, err := ParseSiteChat(siteBody("system", siteSystem, "assistant", " Aria nods at Sam. ", "User", "Sam: hi", "Assistant", "Hi Sam!", "user", "Sam: how are you"))
	if err != nil {
		t.Fatal(err)
	}
	want := SiteChat{
		Card: Draft{
			Name: "Aria", Personality: "Name=(\"Aria\")\nAria remembers {{user}} fondly.", Scenario: "{{user}} and Aria meet at a station.",
			FirstMessage: "Aria nods at {{user}}.", ExampleDialogues: []string{"{{user}}: Hello there.\nAria: \"Hello {{user}}. Not Samuel?\"", "{{user}}: Nice weather."},
			Tags: []string{}, AlternateGreetings: []string{}, CommentsEnabled: true,
		},
		History: []SiteMessage{{"character", "Aria nods at {{user}}."}, {"user", "hi"}, {"character", "Hi {{user}}!"}, {"user", "how are you"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestSiteChatVariations(t *testing.T) {
	for _, junk := range []string{"not json", `{"foo":"bar"}`, `{"messages":3}`, `[]`} {
		if _, err := ParseSiteChat([]byte(junk)); err != ErrNoSiteChat {
			t.Errorf("%s: got %v", junk, err)
		}
	}
	got, err := ParseSiteChat([]byte(`{"messages":[{"role":"system","content":"<b><O'Neil (x)'s persona>P</o'neil (x)'s Persona>"},{"role":"user","content":[{"type":"text","text":"no name"}]},{"role":"user","content":null}]}`))
	if err != nil || got.Card.Name != "O'Neil (x)" || got.Card.Personality != "P" || got.History[0].Content != "no name" {
		t.Errorf("got %+v, %v", got, err)
	}
	if got, _ := ParseSiteChat(siteBody("system", strings.Repeat("<", 50)+"'s Persona>")); got.Card.Name != "" {
		t.Errorf("got %q", got.Card.Name)
	}
}
