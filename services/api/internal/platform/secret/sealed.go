package secret

import (
	"errors"
	"strings"
)

// ErrNotConfigured means there is no ENCRYPTION_KEY, so a secret cannot be
// stored. It is never stored in plaintext instead.
var ErrNotConfigured = errors.New("secret: ENCRYPTION_KEY is not configured, so secrets cannot be stored; set it and restart")

// sealedPrefix marks an encrypted value in a place that used to hold plaintext
// (MCP env and header values, call_api header values and body), so a value
// stored before it was encrypted still reads as itself. services/agent-runner
// reads the same format.
const sealedPrefix = "enc:v1:"

// Protect encrypts a secret bound for a column that holds only ciphertext. An
// empty value stays empty. A nil Encryptor refuses with ErrNotConfigured.
func (e *Encryptor) Protect(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if e == nil {
		return "", ErrNotConfigured
	}
	return e.Encrypt(plaintext)
}

// Seal is Protect with the prefix Open recognises.
func (e *Encryptor) Seal(plaintext string) (string, error) {
	enc, err := e.Protect(plaintext)
	if err != nil || enc == "" {
		return "", err
	}
	return sealedPrefix + enc, nil
}

// Open returns the plaintext of a value written by Seal. A value without the
// prefix is a legacy plaintext one and is returned unchanged.
func (e *Encryptor) Open(stored string) (string, error) {
	enc, sealed := strings.CutPrefix(stored, sealedPrefix)
	if !sealed {
		return stored, nil
	}
	if e == nil {
		return "", ErrNotConfigured
	}
	return e.Decrypt(enc)
}

// IsSealed reports whether v carries the prefix Seal adds.
func IsSealed(v string) bool { return strings.HasPrefix(v, sealedPrefix) }
