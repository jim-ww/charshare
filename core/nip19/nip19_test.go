package nip19

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
)

// Examples from the NIP-19 text.
func TestSpecExamples(t *testing.T) {
	const (
		npub    = "npub10elfcs4fr0l0r8af98jlmgdh9c8tcxjvz9qkw038js35mp4dma8qzvjptg"
		npubHex = "7e7e9c42a91bfef19fa929e5fda1b72e0ebc1a4c1141673e2794234d86addf4e"
		nsec    = "nsec1vl029mgpspedva04g90vltkh6fvh240zqtv9k0t9af8935ke9laqsnlfe5"
		nsecHex = "67dea2ed018072d675f5415ecfaed7d2597555e202d85b3d65ea4e58d2d92ffa"
	)
	pk, err := DecodePublicKey(npub)
	if err != nil || hex.EncodeToString(pk[:]) != npubHex || EncodePublicKey(pk) != npub {
		t.Errorf("npub: %x %v %s", pk, err, EncodePublicKey(pk))
	}
	sk, err := DecodeSecretKey(nsec)
	if err != nil || hex.EncodeToString(sk[:]) != nsecHex || EncodeSecretKey(sk) != nsec {
		t.Errorf("nsec: %x %v %s", sk, err, EncodeSecretKey(sk))
	}
	if _, err := DecodeSecretKey(npub); err == nil {
		t.Error("npub accepted as nsec")
	}
	if _, err := DecodeSecretKey(strings.ToUpper(nsec)); err != nil {
		t.Errorf("upper case: %v", err)
	}
	if _, err := DecodeSecretKey("N" + nsec[1:]); err == nil {
		t.Error("mixed case accepted")
	}
}

// Test vectors from BIP-173.
func TestBIP173(t *testing.T) {
	for _, s := range []string{
		"A12UEL5L",
		"a12uel5l",
		"an83characterlonghumanreadablepartthatcontainsthenumber1andtheexcludedcharactersbio1tt5tgs",
		"?1ezyfcl",
	} {
		if _, _, err := decode(s); err != nil {
			t.Errorf("%q rejected: %v", s, err)
		}
	}
	for _, s := range []string{
		"\x201nwldj5", "\x7f1axkwrx", "\u00801eym55h",
		"an84characterslonghumanreadablepartthatcontainsthenumber1andtheexcludedcharactersbio1569pvx",
		"pzry9x0s0muk", "1pzry9x0s0muk", "x1b4n0q5v", "li1dgmt3",
		"de1lg7wt\xff", "A1G7SGD8", "10a06t8", "1qzzfhee", "", "1",
	} {
		if _, _, err := decode(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestEveryTypoIsRejected(t *testing.T) {
	var key [32]byte
	rand.Read(key[:])
	s := EncodeSecretKey(key)
	for i := range s {
		for _, c := range charset {
			if byte(c) == s[i] {
				continue
			}
			if _, err := DecodeSecretKey(s[:i] + string(c) + s[i+1:]); err == nil {
				t.Fatalf("typo at %d accepted", i)
			}
		}
	}
}
