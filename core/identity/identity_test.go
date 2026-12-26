package identity

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func secret(t *testing.T, s string) [32]byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return [32]byte(b)
}

// Keys from the BIP-340 test vectors.
func TestPublicKeyDerivation(t *testing.T) {
	for sk, pk := range map[string]string{
		"0000000000000000000000000000000000000000000000000000000000000003": "f9308a019258c31049344f85f89d5229b531c845836f99b08601f113bce036f9",
		"b7e151628aed2a6abf7158809cf4f3c762e7160f38b4da56a784d9045190cfef": "dff1d77f2a671c5f36183726db2341be58feae1da2deced843240f7b502ba659",
		"c90fdaa22168c234c4c6628b80dc1cd129024e088a67cc74020bbea63b14e5c9": "dd308afec5777e13121fa72b9cc1b7cc0139715309b086c960e18fd969774eb8",
	} {
		k, err := KeyringFromSecret(secret(t, sk))
		if err != nil || k.PublicKey != pk || k.SecretKey != sk {
			t.Errorf("%s: got %+v, %v", sk, k, err)
		}
	}
}

func TestSecretKeyRange(t *testing.T) {
	const n = "fffffffffffffffffffffffffffffffebaaedce6af48a03bbfd25e8cd0364141"
	for _, bad := range []string{strings.Repeat("0", 64), n, strings.Repeat("f", 64)} {
		if _, err := KeyringFromSecret(secret(t, bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if _, err := KeyringFromSecret(secret(t, n[:63]+"0")); err != nil {
		t.Errorf("n-1 rejected: %v", err)
	}
}

func TestBackupRoundTrip(t *testing.T) {
	k, _ := KeyringFromSecret(secret(t, "67dea2ed018072d675f5415ecfaed7d2597555e202d85b3d65ea4e58d2d92ffa"))
	for _, p := range []*ProfileFields{nil, {}, {Username: "Jim <&> \u2028 ü", Description: "", ImageURL: "https://x/y.png"}} {
		out, err := ExportBackup(k, p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseBackup(out)
		if err != nil || got.Keyring != k {
			t.Fatalf("got %+v, %v", got, err)
		}
		if (p == nil) != (got.ProfileFields == nil) || p != nil && *p != *got.ProfileFields {
			t.Errorf("profile: got %+v, want %+v", got.ProfileFields, p)
		}
	}
}

func TestParseBackupInputs(t *testing.T) {
	const nsec = "nsec1vl029mgpspedva04g90vltkh6fvh240zqtv9k0t9af8935ke9laqsnlfe5"
	if b, err := ParseBackup("\ufeff " + nsec + "\n"); err != nil || b.ProfileFields != nil {
		t.Errorf("bare nsec: %+v, %v", b, err)
	}
	for in, want := range map[string]error{
		"hello": ErrNotBackup, `{"pair":{}}`: ErrOldBackup, `{}`: ErrUnrecognized, `null`: ErrUnrecognized,
		`[]`: ErrUnrecognized, `{"nsec":1}`: ErrUnrecognized, `{"Nsec":"` + nsec + `"}`: ErrUnrecognized,
		nsec[:62] + "q": ErrUnrecognized,
	} {
		if _, err := ParseBackup(in); !errors.Is(err, want) {
			t.Errorf("%q: got %v, want %v", in, err, want)
		}
	}
}
