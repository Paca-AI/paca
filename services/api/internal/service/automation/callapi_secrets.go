package automationsvc

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	"github.com/Paca-AI/api/internal/platform/secret"
)

// WithEncryptor encrypts call_api header values and bodies at rest. Without
// one a node holding either is refused (secret.ErrNotConfigured).
func (s *Service) WithEncryptor(enc *secret.Encryptor) *Service {
	s.encryptor = enc
	return s
}

// sealCallAPIConfig returns next encrypted for storage. Where next holds
// automationdom.MaskedValue, what stored has under the same name is kept, so a
// client can send a config back the way it read it. Kept values never follow
// the node to another URL: that would let anyone who may edit the automation,
// but not read them, have them sent to a server of their choosing.
func (s *Service) sealCallAPIConfig(next, stored json.RawMessage) (json.RawMessage, error) {
	if ambiguousKeys(next) {
		return nil, fmt.Errorf("%w: field names must differ by more than case", automationdom.ErrNodeConfigInvalid)
	}
	var before, after automationdom.ActionConfig
	if len(stored) > 0 {
		if err := json.Unmarshal(stored, &before); err != nil {
			return nil, fmt.Errorf("%w: stored call_api config: %v", automationdom.ErrNodeConfigInvalid, err)
		}
	}
	if err := json.Unmarshal(next, &after); err != nil {
		return nil, fmt.Errorf("%w: %v", automationdom.ErrNodeConfigInvalid, err)
	}
	old := maps.Clone(before.Headers)
	return automationdom.MapCallAPISecrets(next, func(header, value string) (string, error) {
		if value != automationdom.MaskedValue {
			return s.encryptor.Seal(value)
		}
		kept, ok := before.Body, before.Body != ""
		if header != "" {
			kept, ok = old[header]
		}
		if !ok {
			return "", fmt.Errorf("%w: %q has no stored value to keep", automationdom.ErrNodeConfigInvalid, header)
		}
		if after.URL != before.URL {
			return "", automationdom.ErrSecretsReentryRequired
		}
		return kept, nil
	})
}

func isCallAPI(kind automationdom.Kind, nodeType string) bool {
	return kind == automationdom.KindAction && automationdom.ActionType(nodeType) == automationdom.ActionCallAPI
}

// ambiguousKeys reports whether config has two fields that differ only in case.
// encoding/json matches them to the same struct field and the last one wins, so
// which URL is used would depend on the order the keys are stored in.
func ambiguousKeys(config json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(config, &fields) != nil {
		return false
	}
	names := slices.Collect(maps.Keys(fields))
	for i, name := range names {
		for _, other := range names[i+1:] {
			if strings.EqualFold(name, other) {
				return true
			}
		}
	}
	return false
}
