package automationsvc

import (
	"encoding/json"
	"errors"
	"testing"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	"github.com/Paca-AI/api/internal/platform/secret"
)

func TestSealCallAPIConfig(t *testing.T) {
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := (&Service{}).WithEncryptor(enc)
	stored, err := s.sealCallAPIConfig(json.RawMessage(
		`{"method":"POST","url":"https://a.example","headers":{"Authorization":"token"},"body":"payload"}`), nil)
	if err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		next string
		want error
	}{
		"kept":                {`{"url":"https://a.example","headers":{"Authorization":"***"},"body":"***"}`, nil},
		"new values may move": {`{"url":"https://b.example","headers":{"Authorization":"other"}}`, nil},
		"header cannot move":  {`{"url":"https://b.example","headers":{"Authorization":"***"}}`, automationdom.ErrSecretsReentryRequired},
		"body cannot move":    {`{"url":"https://b.example","body":"***"}`, automationdom.ErrSecretsReentryRequired},
		"unknown header":      {`{"url":"https://a.example","headers":{"X-Other":"***"}}`, automationdom.ErrNodeConfigInvalid},
		// Stored keys are reordered, so the other URL would win.
		"second url in another case": {`{"url":"https://b.example","URL":"https://a.example","body":"***"}`, automationdom.ErrNodeConfigInvalid},
	} {
		if _, err := s.sealCallAPIConfig(json.RawMessage(tc.next), stored); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}

	keyless := &Service{}
	if _, err := keyless.sealCallAPIConfig(json.RawMessage(`{"body":"payload"}`), nil); !errors.Is(err, secret.ErrNotConfigured) {
		t.Errorf("without a key: err = %v, want ErrNotConfigured", err)
	}
	// What an earlier version stored stays editable without a key.
	legacy := json.RawMessage(`{"url":"https://a.example","headers":{"Authorization":"token"},"body":"payload"}`)
	if _, err := keyless.sealCallAPIConfig(json.RawMessage(
		`{"method":"PUT","url":"https://a.example","headers":{"Authorization":"***"},"body":"***"}`), legacy); err != nil {
		t.Errorf("keeping legacy values without a key: %v", err)
	}
}
