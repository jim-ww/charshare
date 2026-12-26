// Package share encodes a conversation into a link that opens without an
// account.
package share

import (
	"encoding/base64"
	"errors"
	"strings"

	"charshare/core/jsonx"
)

// FormatVersion changes only when older readers would misread the data.
const FormatVersion = 1

var (
	ErrInvalid = errors.New("Not a valid share link.")
	ErrVersion = errors.New("This share link was made by an incompatible version of Charshare.")
)

type Message struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt int64  `json:"created_at"`
}

type Chat struct {
	Version           int       `json:"v"`
	ChatName          string    `json:"chatName"`
	CharacterID       string    `json:"characterId"`
	CharacterName     string    `json:"characterName"`
	CharacterImageURL *string   `json:"characterImageUrl"`
	UserName          *string   `json:"userName"`
	Messages          []Message `json:"messages"`
}

// Encode returns the value of a share link's d parameter.
func Encode(c Chat) (string, error) {
	c.Version = FormatVersion
	data, err := jsonx.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(data), err
}

func Decode(encoded string) (Chat, error) {
	encoded = strings.TrimRight(strings.NewReplacer("+", "-", "/", "_").Replace(encoded), "=")
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Chat{}, ErrInvalid
	}
	// The version decides whether the other fields can be trusted to match.
	var header struct {
		Version       any `json:"v"`
		CharacterName any `json:"characterName"`
		Messages      any `json:"messages"`
	}
	if jsonx.Unmarshal(data, &header) != nil {
		return Chat{}, ErrInvalid
	}
	_, hasName := header.CharacterName.(string)
	_, hasMessages := header.Messages.([]any)
	if !hasName || !hasMessages {
		return Chat{}, ErrInvalid
	}
	if header.Version != float64(FormatVersion) {
		return Chat{}, ErrVersion
	}
	var chat Chat
	if jsonx.Unmarshal(data, &chat) != nil {
		return Chat{}, ErrInvalid
	}
	return chat, nil
}
