// Package png reads and replaces tEXt metadata in PNG files without touching
// the image data.
package png

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
)

const (
	signature = "\x89PNG\r\n\x1a\n"
	typeText  = "tEXt"
	typeEnd   = "IEND"
)

type chunk struct {
	kind string
	data []byte
}

func parse(b []byte) ([]chunk, error) {
	rest, ok := bytes.CutPrefix(b, []byte(signature))
	if !ok {
		return nil, errors.New("Not a PNG file (bad signature).")
	}
	var chunks []chunk
	for len(rest) > 0 {
		if len(rest) < 8 {
			return nil, errors.New("Truncated PNG chunk header.")
		}
		size, kind := uint64(binary.BigEndian.Uint32(rest)), string(rest[4:8])
		rest = rest[8:]
		if uint64(len(rest)) < size+4 {
			return nil, errors.New("Truncated PNG chunk data.")
		}
		chunks = append(chunks, chunk{kind, rest[:size]})
		rest = rest[size+4:]
		if kind == typeEnd {
			break
		}
	}
	return chunks, nil
}

func serialize(chunks []chunk) []byte {
	out := []byte(signature)
	for _, c := range chunks {
		out = binary.BigEndian.AppendUint32(out, uint32(len(c.data)))
		start := len(out)
		out = append(append(out, c.kind...), c.data...)
		out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[start:]))
	}
	return out
}

func (c chunk) text(keyword string) ([]byte, bool) {
	if c.kind != typeText {
		return nil, false
	}
	return bytes.CutPrefix(c.data, []byte(keyword+"\x00"))
}

// ReadText returns the first tEXt value stored under keyword.
func ReadText(b []byte, keyword string) (string, bool) {
	chunks, err := parse(b)
	if err != nil {
		return "", false
	}
	for _, c := range chunks {
		if text, ok := c.text(keyword); ok {
			return string(text), true
		}
	}
	return "", false
}

// WriteText stores text under keyword, replacing any existing values.
// Both must be ASCII.
func WriteText(b []byte, keyword, text string) ([]byte, error) {
	chunks, err := parse(b)
	if err != nil {
		return nil, err
	}
	added := chunk{typeText, []byte(keyword + "\x00" + text)}
	out := make([]chunk, 0, len(chunks)+1)
	placed := false
	for _, c := range chunks {
		if _, old := c.text(keyword); old {
			continue
		}
		if c.kind == typeEnd {
			out, placed = append(out, added), true
		}
		out = append(out, c)
	}
	if !placed {
		out = append(out, added)
	}
	return serialize(out), nil
}
