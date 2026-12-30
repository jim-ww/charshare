// Package nostr implements the parts of the Nostr protocol the app uses.
package nostr

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
)

// Event is a signed Nostr event (NIP-01).
type Event struct {
	ID        string `json:"id"`
	PubKey    string `json:"pubkey"`
	CreatedAt int64  `json:"created_at"` // Unix seconds
	Kind      uint16 `json:"kind"`
	Tags      []Tag  `json:"tags"`
	Content   string `json:"content"`
	Sig       string `json:"sig"`
}

// Tag is a name followed by its values.
type Tag []string

// Template is an event before signing.
type Template struct {
	CreatedAt int64
	Kind      uint16
	Tags      []Tag
	Content   string
}

// Sign creates an event. Control characters that NIP-01 gives no escape for
// are dropped, because implementations disagree on how they affect the ID.
func Sign(t Template, secret [32]byte) (Event, error) {
	var scalar btcec.ModNScalar
	if overflow := scalar.SetBytes(&secret); overflow != 0 || scalar.IsZero() {
		return Event{}, errors.New("secret key is out of range")
	}
	key, pub := btcec.PrivKeyFromBytes(secret[:])
	e := Event{
		PubKey:    hex.EncodeToString(schnorr.SerializePubKey(pub)),
		CreatedAt: t.CreatedAt,
		Kind:      t.Kind,
		Tags:      make([]Tag, len(t.Tags)),
		Content:   dropControls(t.Content),
	}
	for i, tag := range t.Tags {
		e.Tags[i] = make(Tag, len(tag))
		for j, value := range tag {
			e.Tags[i][j] = dropControls(value)
		}
	}
	id := e.hash(false)
	var aux [32]byte
	rand.Read(aux[:]) // never fails
	sig, err := schnorr.Sign(key, id[:], schnorr.CustomNonce(aux))
	if err != nil {
		return Event{}, err
	}
	e.ID = hex.EncodeToString(id[:])
	e.Sig = hex.EncodeToString(sig.Serialize())
	return e, nil
}

// Verify reports whether the ID matches the contents and the signature is by
// PubKey.
func (e Event) Verify() bool { return e.idMatches() && e.signatureMatches() }

// idMatches reports whether the ID is that of the contents.
func (e Event) idMatches() bool {
	id, ok := decodeHex(e.ID, 32)
	// NIP-01 includes control characters verbatim, while most libraries
	// escape them. Either way the ID covers exactly this content.
	return ok && ([32]byte(id) == e.hash(false) || [32]byte(id) == e.hash(true))
}

// signatureMatches reports whether PubKey has signed the ID.
func (e Event) signatureMatches() bool {
	id, ok := decodeHex(e.ID, 32)
	if !ok {
		return false
	}
	pubkey, ok := decodeHex(e.PubKey, 32)
	if !ok {
		return false
	}
	sig, ok := decodeHex(e.Sig, 64)
	if !ok {
		return false
	}
	pub, err := schnorr.ParsePubKey(pubkey)
	if err != nil {
		return false
	}
	parsed, err := schnorr.ParseSignature(sig)
	return err == nil && parsed.Verify(id, pub)
}

func (e Event) hash(escapeControls bool) [32]byte {
	b := make([]byte, 0, len(e.Content)+256)
	b = append(b, `[0,`...)
	b = appendString(b, e.PubKey, escapeControls)
	b = append(b, ',')
	b = strconv.AppendInt(b, e.CreatedAt, 10)
	b = append(b, ',')
	b = strconv.AppendUint(b, uint64(e.Kind), 10)
	b = append(b, `,[`...)
	for i, tag := range e.Tags {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '[')
		for j, value := range tag {
			if j > 0 {
				b = append(b, ',')
			}
			b = appendString(b, value, escapeControls)
		}
		b = append(b, ']')
	}
	b = append(b, `],`...)
	b = appendString(b, e.Content, escapeControls)
	return sha256.Sum256(append(b, ']'))
}

func appendString(b []byte, s string, escapeControls bool) []byte {
	const digits = "0123456789abcdef"
	b = append(b, '"')
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\n':
			b = append(b, `\n`...)
		case c == '"':
			b = append(b, `\"`...)
		case c == '\\':
			b = append(b, `\\`...)
		case c == '\r':
			b = append(b, `\r`...)
		case c == '\t':
			b = append(b, `\t`...)
		case c == '\b':
			b = append(b, `\b`...)
		case c == '\f':
			b = append(b, `\f`...)
		case c < 0x20 && escapeControls:
			b = append(b, '\\', 'u', '0', '0', digits[c>>4], digits[c&15])
		default:
			b = append(b, c)
		}
	}
	return append(b, '"')
}

func dropControls(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	return strings.Map(func(r rune) rune {
		if r < 0x20 && !strings.ContainsRune("\n\r\t\b\f", r) {
			return -1
		}
		return r
	}, s)
}

// decodeHex accepts only lowercase, as NIP-01 requires.
func decodeHex(s string, size int) ([]byte, bool) {
	if len(s) != size*2 || strings.ToLower(s) != s {
		return nil, false
	}
	b, err := hex.DecodeString(s)
	return b, err == nil
}

// IsPublicKey reports whether s is formatted like a public key.
func IsPublicKey(s string) bool {
	_, ok := decodeHex(s, 32)
	return ok
}

// Value returns the first value of the first tag with this name.
func (e Event) Value(name string) (string, bool) {
	for _, tag := range e.Tags {
		if len(tag) >= 2 && tag[0] == name {
			return tag[1], true
		}
	}
	return "", false
}

// Address identifies what a newer event replaces: the same author and kind,
// plus the d tag for addressable kinds. It's empty for other kinds.
func (e Event) Address() string {
	prefix := strconv.Itoa(int(e.Kind)) + ":" + e.PubKey + ":"
	switch {
	case e.Kind == 0, e.Kind == 3, 10000 <= e.Kind && e.Kind < 20000:
		return prefix
	case 30000 <= e.Kind && e.Kind < 40000:
		d, _ := e.Value("d")
		return prefix + d
	}
	return ""
}

// Newer reports whether e wins over other as the current version. For equal
// times NIP-01 keeps the lowest ID.
func (e Event) Newer(other Event) bool {
	if e.CreatedAt != other.CreatedAt {
		return e.CreatedAt > other.CreatedAt
	}
	return e.ID < other.ID
}
