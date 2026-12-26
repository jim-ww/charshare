// Package nip19 implements the bare-key part of NIP-19 (npub and nsec):
// 32-byte keys in bech32 as defined by BIP-173, not bech32m.
package nip19

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

	prefixPublic = "npub"
	prefixSecret = "nsec"

	checksumLen = 6
	maxLen      = 90
)

var errInvalid = errors.New("invalid bech32 string")

func EncodePublicKey(key [32]byte) string { return encode(prefixPublic, key[:]) }
func EncodeSecretKey(key [32]byte) string { return encode(prefixSecret, key[:]) }

func DecodePublicKey(s string) ([32]byte, error) { return decodeKey(prefixPublic, s) }
func DecodeSecretKey(s string) ([32]byte, error) { return decodeKey(prefixSecret, s) }

// EncodePublicKeyHex encodes a hex key as used in Nostr events.
func EncodePublicKeyHex(key string) (string, error) {
	b, err := hex.DecodeString(key)
	if err != nil || len(b) != 32 {
		return "", errors.New("public key is not 32 bytes of hex")
	}
	return EncodePublicKey([32]byte(b)), nil
}

func decodeKey(prefix, s string) ([32]byte, error) {
	hrp, data, err := decode(s)
	if err != nil {
		return [32]byte{}, err
	}
	if hrp != prefix {
		return [32]byte{}, fmt.Errorf("expected %s, got %s", prefix, hrp)
	}
	if len(data) != 32 {
		return [32]byte{}, fmt.Errorf("%s holds %d bytes, expected 32", prefix, len(data))
	}
	return [32]byte(data), nil
}

func encode(hrp string, data []byte) string {
	values, _ := convertBits(data, 8, 5, true)
	sum := polymod(append(append(expandPrefix(hrp), values...), make([]byte, checksumLen)...)) ^ 1
	var b strings.Builder
	b.WriteString(hrp)
	b.WriteByte('1')
	for _, v := range values {
		b.WriteByte(charset[v])
	}
	for i := range checksumLen {
		b.WriteByte(charset[(sum>>(5*(checksumLen-1-i)))&31])
	}
	return b.String()
}

func decode(s string) (string, []byte, error) {
	if len(s) > maxLen {
		return "", nil, errInvalid
	}
	lower := strings.ToLower(s)
	if s != lower && s != strings.ToUpper(s) {
		return "", nil, errInvalid
	}
	sep := strings.LastIndexByte(lower, '1')
	if sep < 1 || len(lower)-sep-1 < checksumLen {
		return "", nil, errInvalid
	}
	hrp := lower[:sep]
	for i := range len(hrp) {
		if hrp[i] < 33 || hrp[i] > 126 {
			return "", nil, errInvalid
		}
	}
	values := make([]byte, 0, len(lower)-sep-1)
	for i := sep + 1; i < len(lower); i++ {
		v := strings.IndexByte(charset, lower[i])
		if v < 0 {
			return "", nil, errInvalid
		}
		values = append(values, byte(v))
	}
	if polymod(append(expandPrefix(hrp), values...)) != 1 {
		return "", nil, errInvalid
	}
	data, ok := convertBits(values[:len(values)-checksumLen], 5, 8, false)
	if !ok {
		return "", nil, errInvalid
	}
	return hrp, data, nil
}

func expandPrefix(hrp string) []byte {
	out := make([]byte, 0, len(hrp)*2+1)
	for i := range len(hrp) {
		out = append(out, hrp[i]>>5)
	}
	out = append(out, 0)
	for i := range len(hrp) {
		out = append(out, hrp[i]&31)
	}
	return out
}

func polymod(values []byte) uint32 {
	generator := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i, g := range generator {
			if top>>i&1 == 1 {
				chk ^= g
			}
		}
	}
	return chk
}

// convertBits regroups bits. Without pad, leftover bits must be zero and
// fewer than a whole input group, as BIP-173 requires.
func convertBits(data []byte, from, to uint, pad bool) ([]byte, bool) {
	var acc uint32
	var bits uint
	var out []byte
	for _, v := range data {
		acc = acc<<from | uint32(v)
		bits += from
		for bits >= to {
			bits -= to
			out = append(out, byte(acc>>bits&(1<<to-1)))
		}
		acc &= 1<<bits - 1
	}
	if pad {
		if bits > 0 {
			out = append(out, byte(acc<<(to-bits)&(1<<to-1)))
		}
		return out, true
	}
	return out, bits < from && acc == 0
}
