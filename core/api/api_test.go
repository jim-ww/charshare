package api

import (
	"strings"
	"testing"
)

func TestCall(t *testing.T) {
	out, err := Call("card.parseJSON", []byte(`"{\"name\":\"Nova\"}"`))
	if err != nil || !strings.Contains(string(out), `"name":"Nova"`) || !strings.Contains(string(out), `"tags":[]`) {
		t.Errorf("got %s, %v", out, err)
	}
	for name, input := range map[string]string{"nope": `1`, "card.parseJSON": `{`, "share.decode": `"%"`} {
		if out, err := Call(name, []byte(input)); err == nil || out != nil {
			t.Errorf("%s: got %s, %v", name, out, err)
		}
	}
}

func TestCallRecoversFromPanics(t *testing.T) {
	operations["panic"] = func([]byte) ([]byte, error) { panic("boom") }
	defer delete(operations, "panic")
	if _, err := Call("panic", nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("got %v", err)
	}
}
