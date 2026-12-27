package environmentsvc

import "github.com/Paca-AI/api/internal/platform/secret"

// testEncryptor stands for an instance with ENCRYPTION_KEY set.
func testEncryptor() *secret.Encryptor {
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		panic(err)
	}
	return enc
}
