package agentsvc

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

// openAll decrypts stored MCP values.
func openAll(t *testing.T, stored map[string]string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(stored))
	for k, v := range stored {
		plain, err := testEncryptor().Open(v)
		if err != nil {
			t.Fatalf("open %s: %v", k, err)
		}
		out[k] = plain
	}
	return out
}
