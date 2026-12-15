import type { Agent } from "./agent-api";
import type { Notification } from "./notification-api";
import type { ProjectMember } from "./project-api";
import type {
	AgentProviderInfo,
	AvatarIdentity,
	AvatarSubject,
} from "./provider-logos";

function agentProviderInfo(
	agent: Pick<
		Agent,
		"agent_type" | "llm_provider" | "acp_provider" | "cli_provider"
	>,
): AgentProviderInfo {
	return {
		agentType: agent.agent_type,
		llmProvider: agent.llm_provider,
		acpProvider: agent.acp_provider,
		cliProvider: agent.cli_provider,
	};
}

/**
 * An Agent record. `size` picks which uploaded variant to prefer: "full" for
 * large headers, "thumb" (default) for every small chip/list use.
 */
export function agentAvatar(
	agent: Pick<
		Agent,
		| "name"
		| "avatar_url"
		| "avatar_thumb_url"
		| "agent_type"
		| "llm_provider"
		| "acp_provider"
		| "cli_provider"
	>,
	size: "full" | "thumb" = "thumb",
): AvatarIdentity {
	return {
		name: agent.name,
		type: "agent",
		avatarUrl: size === "full" ? agent.avatar_url : agent.avatar_thumb_url,
		agent: agentProviderInfo(agent),
	};
}

/** A service account record. */
export function serviceAccountAvatar(account: {
	name: string;
	avatar_url?: string | null;
	avatar_thumb_url?: string | null;
}): AvatarIdentity {
	return {
		name: account.name,
		type: "service_account",
		avatarUrl: account.avatar_thumb_url,
	};
}

/** A user record (profile, admin user list, user menu). */
export function userAvatar(user: {
	full_name?: string;
	username?: string;
	avatar_url?: string | null;
	avatar_thumb_url?: string | null;
}): AvatarIdentity {
	return {
		name: user.full_name || user.username || "",
		type: "human",
		avatarUrl: user.avatar_thumb_url,
	};
}

/** A project (sidebar switcher, project cards, settings): initials fallback. */
export function projectAvatar(project: {
	name: string;
	avatar_thumb_url?: string | null;
}): AvatarIdentity {
	return {
		name: project.name,
		type: "human",
		avatarUrl: project.avatar_thumb_url,
	};
}

/** Maps an API `member_type` string onto an AvatarSubject. */
export function avatarSubjectOf(memberType: string | undefined): AvatarSubject {
	if (memberType === "agent") return "agent";
	if (memberType === "service_account") return "service_account";
	return "human";
}

/** The lighter-weight ProjectMember projection (team page, pickers, chips). */
export function memberAvatar(
	member: Pick<
		ProjectMember,
		| "full_name"
		| "username"
		| "avatar_thumb_url"
		| "member_type"
		| "agent_type"
		| "agent_llm_provider"
		| "agent_acp_provider"
		| "agent_cli_provider"
	>,
): AvatarIdentity {
	return {
		name: member.full_name || member.username,
		type: avatarSubjectOf(member.member_type),
		avatarUrl: member.avatar_thumb_url,
		agent: {
			agentType: member.agent_type,
			llmProvider: member.agent_llm_provider,
			acpProvider: member.agent_acp_provider,
			cliProvider: member.agent_cli_provider,
		},
	};
}

/** The notification list's actor projection (notification-bell.tsx). */
export function notificationActorAvatar(
	n: Pick<
		Notification,
		| "actor_full_name"
		| "actor_username"
		| "actor_avatar_thumb_url"
		| "actor_member_type"
		| "actor_agent_type"
		| "actor_agent_llm_provider"
		| "actor_agent_acp_provider"
		| "actor_agent_cli_provider"
	>,
): AvatarIdentity {
	return {
		name: n.actor_full_name || n.actor_username,
		type: avatarSubjectOf(n.actor_member_type),
		avatarUrl: n.actor_avatar_thumb_url,
		agent: {
			agentType: n.actor_agent_type,
			llmProvider: n.actor_agent_llm_provider,
			acpProvider: n.actor_agent_acp_provider,
			cliProvider: n.actor_agent_cli_provider,
		},
	};
}
