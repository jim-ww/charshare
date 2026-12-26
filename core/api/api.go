// Package api exposes the core as named operations taking and returning JSON,
// for frontends that can't call Go directly.
package api

import (
	"fmt"

	"charshare/core/card"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/share"
)

type operation func(input []byte) ([]byte, error)

type embedCardInput struct {
	Image []byte     `json:"image"`
	Card  card.Draft `json:"card"`
}

type exportBackupInput struct {
	Keyring identity.Keyring        `json:"keyring"`
	Profile *identity.ProfileFields `json:"profile"`
}

var operations = map[string]operation{
	"card.parseJSON": wrap(func(in string) (card.Draft, error) { return card.ParseJSON([]byte(in)) }),
	"card.parsePNG":  wrap(card.ParsePNG),
	"card.embedPNG": wrap(func(in embedCardInput) ([]byte, error) {
		return card.EmbedPNG(in.Image, in.Card)
	}),
	"identity.exportBackup": wrap(func(in exportBackupInput) (string, error) {
		return identity.ExportBackup(in.Keyring, in.Profile)
	}),
	"identity.parseBackup": wrap(identity.ParseBackup),
	"share.encode":         wrap(share.Encode),
	"share.decode":         wrap(share.Decode),
}

// Call runs an operation. Byte slices are base64 strings in the JSON.
func Call(name string, input []byte) (output []byte, err error) {
	op, ok := operations[name]
	if !ok {
		return nil, fmt.Errorf("unknown operation %q", name)
	}
	defer func() {
		if r := recover(); r != nil {
			output, err = nil, fmt.Errorf("%s: internal error: %v", name, r)
		}
	}()
	return op(input)
}

func wrap[In, Out any](f func(In) (Out, error)) operation {
	return func(input []byte) ([]byte, error) {
		var in In
		if err := jsonx.Unmarshal(input, &in); err != nil {
			return nil, fmt.Errorf("invalid input: %w", err)
		}
		out, err := f(in)
		if err != nil {
			return nil, err
		}
		return jsonx.Marshal(out)
	}
}
