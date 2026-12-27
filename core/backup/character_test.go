package backup

import "testing"

func TestParseCharacter(t *testing.T) {
	own, err := ParseCharacter([]byte(`{"id":"x","name":"A","media":[{"url":"https://a/b.png","type":"image"}],"first_message":"hi","tags":null,"nsfw":true,"future":1}`))
	if err != nil || own.FirstMessage != "hi" || own.Media[0].Type != "image" || own.Tags == nil || !own.NSFW || !own.CommentsEnabled {
		t.Errorf("got %+v, %v", own, err)
	}
	for _, file := range []string{
		`{"name":"A","description":"d","first_mes":"hi","mes_example":"<START>\none"}`,
		`{"name":"A","description":"d","first_mes":"hi","mes_example":"one","spec":"chara_card_v2","data":{"name":"A","description":"d","first_mes":"hi","mes_example":"one"}}`,
	} {
		got, err := ParseCharacter([]byte(file))
		if err != nil || got.Name != "A" || got.FirstMessage != "hi" || len(got.ExampleDialogues) != 1 || got.Media == nil {
			t.Errorf("%s: got %+v, %v", file, got, err)
		}
	}
	for _, junk := range []string{"", "[]", `{"id":"x"}`, `{"name":3}`, "\x89PNG\r\n\x1a\n"} {
		if got, err := ParseCharacter([]byte(junk)); err == nil {
			t.Errorf("%q: got %+v", junk, got)
		}
	}
	for file, want := range map[string]string{
		"\xff\xd8\xff\xe0 a photo": "This file is neither JSON nor a PNG character card.",
		`{"name":`:                 "Not valid JSON.",
		"\x89PNG\r\n\x1a\n":        "No embedded character card found in this PNG.",
	} {
		if _, err := ParseCharacter([]byte(file)); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", file, err, want)
		}
	}
}
