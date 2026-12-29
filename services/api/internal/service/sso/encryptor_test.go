package sso

import (
	"testing"

	"github.com/Paca-AI/api/internal/platform/secret"
)

// testEncryptor stands for an instance with ENCRYPTION_KEY set.
func testEncryptor() *secret.Encryptor {
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		panic(err)
	}
	return enc
}

func opened(t *testing.T, stored string) string {
	t.Helper()
	plain, err := testEncryptor().Decrypt(stored)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	return plain
}
