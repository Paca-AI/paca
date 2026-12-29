package acp

import (
	"encoding/json"
	"fmt"
)

// rpcID preserves a JSON-RPC id as either a number or a string. Goose's
// server-initiated requests use string ids, while responses to our own
// numeric requests use numbers.
type rpcID struct {
	number   int64
	text     string
	isString bool
}

func (id *rpcID) UnmarshalJSON(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if data[0] == '"' {
		if err := json.Unmarshal(data, &id.text); err != nil {
			return fmt.Errorf("decoding string rpc id: %w", err)
		}
		id.isString = true
		return nil
	}
	if err := json.Unmarshal(data, &id.number); err != nil {
		return fmt.Errorf("decoding numeric rpc id: %w", err)
	}
	return nil
}

func (id rpcID) MarshalJSON() ([]byte, error) {
	if id.isString {
		return json.Marshal(id.text)
	}
	return json.Marshal(id.number)
}

func (id rpcID) equalNumber(n int64) bool {
	return !id.isString && id.number == n
}
