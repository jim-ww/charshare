package card

import (
	"bytes"
	"encoding/base64"
	"image"
	stdpng "image/png"
	"reflect"
	"testing"

	"charshare/core/png"
)

func TestParseV1(t *testing.T) {
	got, err := ParseJSON([]byte(`{"name":"Nova","description":"desc","personality":"kind","scenario":"space","first_mes":"Hello!","tags":["ignored in V1"],
		"mes_example":"<START>\n{{user}}: hi\n{{char}}: hey\n<start>\n{{user}}: bye"}`))
	want := Draft{Name: "Nova", Description: "desc", Personality: "kind", Scenario: "space", FirstMessage: "Hello!", CommentsEnabled: true,
		ExampleDialogues: []string{"{{user}}: hi\n{{char}}: hey", "{{user}}: bye"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestParseToleratesWrongTypes(t *testing.T) {
	got, err := ParseJSON([]byte(`{"spec":"chara_card_v2","data":{"name":"N","description":null,"tags":["a",1,null,"b"],"alternate_greetings":"x","scenario":5}}`))
	want := Draft{Name: "N", Tags: []string{"a", "b"}, CommentsEnabled: true}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestParseRejects(t *testing.T) {
	for _, in := range []string{"", "not json", "null", "[]", "3", "{}", `{"name":""}`, `{"name":1}`, `{"Name":"x"}`,
		`{"spec":"chara_card_v2"}`, `{"spec":"chara_card_v2","name":"outside data"}`} {
		if _, err := ParseJSON([]byte(in)); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestPNGRoundTrip(t *testing.T) {
	var b bytes.Buffer
	stdpng.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	if _, err := ParsePNG(b.Bytes()); err == nil {
		t.Error("PNG without a card accepted")
	}
	want := Draft{Name: "Ария 👋 <&> \u2028", Description: "d", SystemPrompt: "s", FirstMessage: "hi", Tags: []string{"a"},
		AlternateGreetings: []string{"x", "y"}, ExampleDialogues: []string{"one\ntwo", "three"}, CommentsEnabled: true}
	image := b.Bytes()
	for range 2 {
		var err error
		if image, err = EmbedPNG(image, want); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := ParsePNG(image); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestPNGBase64Variants(t *testing.T) {
	var b bytes.Buffer
	stdpng.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	for _, text := range []string{
		base64.StdEncoding.EncodeToString([]byte("\ufeff{\"name\":\"N\"}")),
		base64.RawStdEncoding.EncodeToString([]byte(`{"name":"N"}`)),
		"eyJuYW1l\r\nIjoiTiJ9 ",
	} {
		image, _ := png.WriteText(b.Bytes(), pngKeyword, text)
		if got, err := ParsePNG(image); err != nil || got.Name != "N" {
			t.Errorf("%q: %+v, %v", text, got, err)
		}
	}
}
