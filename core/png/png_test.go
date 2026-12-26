package png

import (
	"bytes"
	"image"
	stdpng "image/png"
	"testing"
)

func sample(t testing.TB) []byte {
	var b bytes.Buffer
	if err := stdpng.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWriteReplacesAndStaysDecodable(t *testing.T) {
	out := sample(t)
	for _, text := range []string{"first", "", "second"} {
		var err error
		if out, err = WriteText(out, "chara", text); err != nil {
			t.Fatal(err)
		}
		if got, ok := ReadText(out, "chara"); !ok || got != text {
			t.Errorf("got %q, %v", got, ok)
		}
		// The standard decoder checks every CRC.
		if _, err := stdpng.Decode(bytes.NewReader(out)); err != nil {
			t.Error(err)
		}
	}
	if n := bytes.Count(out, []byte("tEXt")); n != 1 {
		t.Errorf("%d tEXt chunks", n)
	}
	if _, ok := ReadText(out, "char"); ok {
		t.Error("matched a keyword prefix")
	}
}

func TestTruncated(t *testing.T) {
	full, _ := WriteText(sample(t), "chara", "x")
	chunks, _ := parse(full)
	// A file cut exactly between chunks is accepted, as the web app does.
	boundaries := map[int]bool{len(signature): true}
	for i := range chunks {
		boundaries[len(serialize(chunks[:i+1]))] = true
	}
	for i := range len(full) {
		if _, err := parse(full[:i]); (err == nil) != boundaries[i] {
			t.Errorf("cut at %d: %v", i, err)
		}
	}
	if _, err := parse([]byte(signature + "\xff\xff\xff\xffIDAT")); err == nil {
		t.Error("huge chunk length accepted")
	}
	if _, err := WriteText([]byte("GIF89a"), "k", "v"); err == nil {
		t.Error("non-PNG accepted")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(sample(f))
	f.Fuzz(func(t *testing.T, b []byte) {
		if out, err := WriteText(b, "chara", "v"); err == nil {
			if got, ok := ReadText(out, "chara"); !ok || got != "v" {
				t.Errorf("lost the written text")
			}
		}
	})
}
