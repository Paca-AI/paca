package agent

// Interrupt reasons recorded in agent_conversations.interrupt_reason when a
// turn ends without completing. They must match the CHECK constraint in
// services/api's migration 000105_add_conversation_interrupt_reason_and_retry.sql.
const (
	InterruptRunnerShutdown     = "runner_shutdown"
	InterruptOrphaned           = "orphaned"
	InterruptTimeout            = "timeout"
	InterruptMaxToolCalls       = "max_tool_calls"
	InterruptProviderRateLimit  = "provider_rate_limit"
	InterruptProviderCredits    = "provider_credits"
	InterruptSandboxStartFailed = "sandbox_start_failed"
	InterruptBridgeOffline      = "bridge_offline"
	InterruptError              = "error"
)
