package share

import (
	"encoding/base64"
	"errors"
	"reflect"
	"regexp"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	name := "Jim"
	want := Chat{Version: 1, ChatName: "c", CharacterID: "pk:id", CharacterName: "Aria", UserName: &name,
		Messages: []Message{{"character", "Hi <b>&\u2028", 1767225600000}, {"user", "👋 ünïcödé", 2}}}
	encoded, err := Encode(want)
	if err != nil || !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(encoded) {
		t.Fatalf("%q, %v", encoded, err)
	}
	if got, err := Decode(encoded); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestDecodeRejects(t *testing.T) {
	for in, want := range map[string]error{
		``: ErrInvalid, `null`: ErrInvalid, `{"foo":"bar"}`: ErrInvalid,
		`{"v":1,"characterName":"a","messages":{}}`:               ErrInvalid,
		`{"v":1,"characterName":"a","messages":[1]}`:              ErrInvalid,
		`{"v":2,"characterName":"a","messages":[{"content":{}}]}`: ErrVersion,
		`{"characterName":"a","messages":[]}`:                     ErrVersion,
	} {
		if _, err := Decode(base64.RawURLEncoding.EncodeToString([]byte(in))); !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", in, err, want)
		}
	}
	if _, err := Decode("not-valid-base64!!!"); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
}
