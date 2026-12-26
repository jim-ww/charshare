package jsonx

import (
	"encoding/json/jsontext"
	"testing"
)

func TestMapKeepsOrderAndRawValues(t *testing.T) {
	const in = `{"z":{"b":1,"a":"\ud83d"},"a":[1.50],"m":null}`
	var m Map[jsontext.Value]
	if err := Unmarshal([]byte(in), &m); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		if out, err := Marshal(m); err != nil || string(out) != want {
			t.Errorf("got %s, %v, want %s", out, err, want)
		}
	}
	check(in)
	m.Set("a", jsontext.Value("2"))
	m.Set("new", jsontext.Value("3"))
	m.Delete("m")
	m.Delete("missing")
	check(`{"z":{"b":1,"a":"\ud83d"},"a":2,"new":3}`)

	if err := Unmarshal([]byte("null"), &m); err != nil || m.Len() != 0 {
		t.Errorf("null: %v", err)
	}
	check(`{}`)
	for _, bad := range []string{`[]`, `1`, `{"a":}`, `{`} {
		if err := Unmarshal([]byte(bad), &m); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
