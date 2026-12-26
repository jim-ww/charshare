package nostr

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"

	"charshare/core/jsonx"
)

var secret = [32]byte{31: 3}

func sign(t *testing.T, template Template) Event {
	t.Helper()
	e, err := Sign(template, secret)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// The official BIP-340 vectors, limited to the 32-byte messages Nostr uses.
func TestBIP340(t *testing.T) {
	file, err := os.Open("testdata/bip340.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	rows, err := csv.NewReader(file).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	signed, verified := 0, 0
	for _, row := range rows[1:] {
		unhex := func(i int) []byte {
			b, err := hex.DecodeString(row[i])
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		message, want := unhex(4), row[6] == "TRUE"
		if len(message) != 32 {
			continue
		}
		if row[1] != "" {
			key, _ := btcec.PrivKeyFromBytes(unhex(1))
			sig, err := schnorr.Sign(key, message, schnorr.CustomNonce([32]byte(unhex(3))))
			if err != nil || !strings.EqualFold(hex.EncodeToString(sig.Serialize()), row[5]) {
				t.Errorf("vector %s: wrong signature, %v", row[0], err)
			}
			signed++
		}
		got := false
		if pub, err := schnorr.ParsePubKey(unhex(2)); err == nil {
			if sig, err := schnorr.ParseSignature(unhex(5)); err == nil {
				got = sig.Verify(message, pub)
			}
		}
		if got != want {
			t.Errorf("vector %s: got %v (%s)", row[0], got, row[7])
		}
		verified++
	}
	if signed < 4 || verified < 15 {
		t.Errorf("only %d signed and %d verified", signed, verified)
	}
}

func TestSerialization(t *testing.T) {
	e := Event{PubKey: "ab", CreatedAt: 5, Kind: 1, Tags: []Tag{{"t", "x"}, {}}, Content: "\n\"\\\r\t\b\f</&>\u2028\x7f é"}
	const want = `[0,"ab",5,1,[["t","x"],[]],"\n\"\\\r\t\b\f</&>` + "\u2028\x7f é" + `"]`
	if e.hash(false) != sha256.Sum256([]byte(want)) || e.hash(true) != sha256.Sum256([]byte(want)) {
		t.Error("wrong serialization")
	}
	control := Event{Content: "\x01\x1f"}
	if control.hash(false) != sha256.Sum256([]byte("[0,\"\",0,0,[],\"\x01\x1f\"]")) ||
		control.hash(true) != sha256.Sum256([]byte(`[0,"",0,0,[],"\u0001\u001f"]`)) {
		t.Error("wrong control characters")
	}
}

func TestSignedEventsVerify(t *testing.T) {
	e := sign(t, Template{CreatedAt: 1, Kind: 1, Tags: []Tag{{"t", "a\x00b"}}, Content: "a\x01\n\xffb"})
	if e.Tags[0][1] != "ab" || e.Content != "a\n\uFFFDb" {
		t.Errorf("got %+v", e)
	}
	data, _ := jsonx.Marshal(e)
	var got Event
	if err := jsonx.Unmarshal(data, &got); err != nil || !got.Verify() {
		t.Errorf("%s: %v", data, err)
	}
	if e.PubKey != "f9308a019258c31049344f85f89d5229b531c845836f99b08601f113bce036f9" {
		t.Error("wrong public key")
	}
}

func TestVerifyRejectsAnyChange(t *testing.T) {
	good := sign(t, Template{CreatedAt: 1, Kind: 1, Tags: []Tag{{"t", "x"}}, Content: "hi"})
	other, _ := Sign(Template{CreatedAt: 1, Kind: 1, Tags: []Tag{{"t", "x"}}, Content: "hi"}, [32]byte{31: 4})
	for name, change := range map[string]func(*Event){
		"content":       func(e *Event) { e.Content += "!" },
		"time":          func(e *Event) { e.CreatedAt++ },
		"kind":          func(e *Event) { e.Kind++ },
		"tag":           func(e *Event) { e.Tags = []Tag{{"t", "y"}} },
		"split tag":     func(e *Event) { e.Tags = []Tag{{"t"}, {"x"}} },
		"author":        func(e *Event) { e.PubKey = other.PubKey },
		"author and ID": func(e *Event) { e.PubKey, e.ID = other.PubKey, other.ID },
		"signature":     func(e *Event) { e.Sig = other.Sig },
		"uppercase ID":  func(e *Event) { e.ID = strings.ToUpper(e.ID) },
		"uppercase sig": func(e *Event) { e.Sig = strings.ToUpper(e.Sig) },
		"empty":         func(e *Event) { *e = Event{} },
	} {
		e := good
		if change(&e); e.Verify() {
			t.Errorf("%s: accepted", name)
		}
	}
	if !good.Verify() {
		t.Error("original rejected")
	}
}

func TestReplacement(t *testing.T) {
	pk := "aa"
	for _, test := range []struct {
		event Event
		want  string
	}{
		{Event{Kind: 0, PubKey: pk}, "0:aa:"}, {Event{Kind: 1, PubKey: pk}, ""}, {Event{Kind: 3, PubKey: pk}, "3:aa:"},
		{Event{Kind: 9999, PubKey: pk}, ""}, {Event{Kind: 10002, PubKey: pk}, "10002:aa:"}, {Event{Kind: 20000, PubKey: pk}, ""},
		{Event{Kind: 31333, PubKey: pk, Tags: []Tag{{"d", "x:y"}, {"d", "z"}}}, "31333:aa:x:y"}, {Event{Kind: 40000, PubKey: pk}, ""},
	} {
		if got := test.event.Address(); got != test.want {
			t.Errorf("kind %d: got %q", test.event.Kind, got)
		}
	}
	a, b := Event{ID: "a", CreatedAt: 1}, Event{ID: "b", CreatedAt: 1}
	if !a.Newer(b) || b.Newer(a) || a.Newer(a) || !(Event{ID: "z", CreatedAt: 2}).Newer(a) {
		t.Error("wrong order")
	}
}

func TestFilter(t *testing.T) {
	e := Event{ID: "i", PubKey: "p", Kind: 7, CreatedAt: 10, Tags: []Tag{{"t", "a"}, {"t", "b", "c"}, {"x"}}}
	for _, test := range []struct {
		filter Filter
		json   string
		want   bool
	}{
		{Filter{}, `{}`, true},
		{Filter{IDs: []string{"i"}, Authors: []string{"q", "p"}, Kinds: []uint16{7}}, `{"authors":["q","p"],"ids":["i"],"kinds":[7]}`, true},
		{Filter{Kinds: []uint16{0}}, `{"kinds":[0]}`, false},
		{Filter{Kinds: []uint16{}}, `{"kinds":[]}`, false},
		{Filter{Since: 10, Until: 10, Limit: 5}, `{"limit":5,"since":10,"until":10}`, true},
		{Filter{Since: 11}, `{"since":11}`, false},
		{Filter{Until: 9}, `{"until":9}`, false},
		{Filter{Tags: map[string][]string{"t": {"b"}}}, `{"#t":["b"]}`, true},
		{Filter{Tags: map[string][]string{"t": {"c"}}}, `{"#t":["c"]}`, false},
		{Filter{Tags: map[string][]string{"x": {""}}}, `{"#x":[""]}`, false},
	} {
		if got := test.filter.Matches(e); got != test.want {
			t.Errorf("%s: got %v", test.json, got)
		}
		var got, want any
		data, err := jsonx.Marshal(test.filter)
		jsonx.Unmarshal(data, &got)
		jsonx.Unmarshal([]byte(test.json), &want)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %s, want %s, %v", data, test.json, err)
		}
	}
	if !(Filter{Tags: map[string][]string{"e": {}}}).Impossible() || (Filter{}).Impossible() {
		t.Error("wrong Impossible")
	}
}
