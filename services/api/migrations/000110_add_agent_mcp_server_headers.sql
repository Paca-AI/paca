-- 000110_add_agent_mcp_server_headers.sql
-- HTTP headers for an agent's http/sse MCP servers. Hosted MCP servers and
-- MCP gateways authenticate the caller through request headers
-- (Authorization: Bearer ..., an API-key header), and agent-runner used to
-- send every http/sse server to goose with an empty header list, so an LLM
-- agent could not reach any of them. Stored like env: a JSONB object of
-- name -> value, masked in API responses when the name looks secret.
ALTER TABLE agent_mcp_servers
    ADD COLUMN IF NOT EXISTS headers JSONB NOT NULL DEFAULT '{}'::jsonb;
