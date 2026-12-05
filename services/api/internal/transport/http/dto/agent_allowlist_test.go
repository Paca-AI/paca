package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateAgentRequest_ProjectAllowlist(t *testing.T) {
	parse := func(body string) UpdateAgentRequest {
		var r UpdateAgentRequest
		require.NoError(t, json.Unmarshal([]byte(body), &r))
		return r
	}

	omitted, err := parse(`{}`).ProjectAllowlist()
	require.NoError(t, err)
	assert.Nil(t, omitted)

	cleared, err := parse(`{"allowed_project_ids":null}`).ProjectAllowlist()
	require.NoError(t, err)
	require.NotNil(t, cleared)
	assert.Nil(t, cleared.IDs)

	none, err := parse(`{"allowed_project_ids":[]}`).ProjectAllowlist()
	require.NoError(t, err)
	require.NotNil(t, none.IDs)
	assert.Empty(t, *none.IDs)

	_, err = parse(`{"allowed_project_ids":["nope"]}`).ProjectAllowlist()
	assert.Error(t, err)
}
