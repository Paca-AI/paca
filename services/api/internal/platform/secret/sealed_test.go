package secret

import (
	"errors"
	"testing"
)

func TestSealAndOpen(t *testing.T) {
	enc, err := NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := enc.Seal("token")
	if err != nil || !IsSealed(sealed) || sealed == "token" {
		t.Fatalf("Seal = %q, %v", sealed, err)
	}
	for stored, want := range map[string]string{sealed: "token", "legacy-plaintext": "legacy-plaintext", "": ""} {
		if got, err := enc.Open(stored); err != nil || got != want {
			t.Errorf("Open(%q) = %q, %v, want %q", stored, got, err, want)
		}
	}
	// A value that only looks sealed is encrypted like any other, so nobody can
	// have someone else's ciphertext decrypted for them.
	twice, err := enc.Seal(sealed)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := enc.Open(twice); got != sealed {
		t.Errorf("Open(Seal(sealed)) = %q, want the literal input", got)
	}
}

func TestWithoutKeyNothingIsStored(t *testing.T) {
	var enc *Encryptor
	for name, fn := range map[string]func(string) (string, error){"Protect": enc.Protect, "Seal": enc.Seal} {
		if got, err := fn("token"); !errors.Is(err, ErrNotConfigured) || got != "" {
			t.Errorf("%s = %q, %v, want ErrNotConfigured", name, got, err)
		}
		if got, err := fn(""); err != nil || got != "" {
			t.Errorf("%s of nothing = %q, %v", name, got, err)
		}
	}
	if got, err := enc.Open("legacy-plaintext"); err != nil || got != "legacy-plaintext" {
		t.Errorf("Open of a legacy value = %q, %v", got, err)
	}
	if _, err := enc.Open(sealedPrefix + "x"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Open of a sealed value = %v, want ErrNotConfigured", err)
	}
}
