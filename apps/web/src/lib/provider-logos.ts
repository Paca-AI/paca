import { stableSignedUrl } from "./avatar-url";

export { stableSignedUrl } from "./avatar-url";

// Default agent avatar placeholders, shown when an agent has no custom
// uploaded avatar — one recognizable brand mark per LLM/ACP provider instead
// of bare initials. Assets are static SVGs served from public/provider-logos
// (sourced from @lobehub/icons-static-svg, MIT licensed), not part of the
// upload/S3 pipeline: they're a pure display fallback, same tier as the
// initials fallback they replace.
//
// Deliberately covers only the mainstream providers users are realistically
// likely to pick — not the full ~115-entry raw LLM catalog (most of which
// are non-chat or extremely niche). Anything unmapped here falls back to the
// Paca avatar (see resolveAvatarSrc below).
const LLM_PROVIDER_LOGOS: Record<string, string> = {
	anthropic: "/provider-logos/anthropic.svg",
	openai: "/provider-logos/openai.svg",
	gemini: "/provider-logos/gemini.svg",
	mistral: "/provider-logos/mistral.svg",
	cohere: "/provider-logos/cohere.svg",
	xai: "/provider-logos/xai.svg",
	deepseek: "/provider-logos/deepseek.svg",
	groq: "/provider-logos/groq.svg",
	perplexity: "/provider-logos/perplexity.svg",
	openrouter: "/provider-logos/openrouter.svg",
	ollama: "/provider-logos/ollama.svg",
	azure: "/provider-logos/azure.svg",
	bedrock: "/provider-logos/bedrock.svg",
	meta_llama: "/provider-logos/meta_llama.svg",
	vertex_ai: "/provider-logos/vertex_ai.svg",
	fluxionai: "/provider-logos/fluxionai.svg",
	opencode: "/provider-logos/opencode.svg",
	opencode_go: "/provider-logos/opencode.svg",
};

// "custom" has no fixed provider identity, so it's intentionally unmapped —
// falls back to the Paca avatar like any other unmapped provider. "goose" is
// likewise unmapped for now, not because it lacks an identity but because no
// Goose asset has been sourced from @lobehub/icons-static-svg yet (see the
// module doc comment) — add an entry once one has, rather than guessing at
// a path that doesn't exist on disk.
const ACP_PROVIDER_LOGOS: Record<string, string> = {
	"claude-code": "/provider-logos/claude-code.svg",
	codex: "/provider-logos/codex.svg",
	"gemini-cli": "/provider-logos/gemini-cli.svg",
	opencode: "/provider-logos/opencode.svg",
};

function lookupProviderLogo(
	agentType: string | undefined,
	llmProvider: string | undefined,
	acpProvider: string | null | undefined,
	cliProvider?: string | null,
): string | undefined {
	if (agentType === "acp") {
		return acpProvider ? ACP_PROVIDER_LOGOS[acpProvider] : undefined;
	}
	if (agentType === "provider_cli") {
		// Same brand marks as ACP_PROVIDER_LOGOS — cli_provider and
		// acp_provider name the same underlying CLI, just via two different
		// execution paths (see agentdom.Agent.CLIProvider's doc comment).
		// cursor-agent has no entry (no asset sourced yet — same reasoning
		// as "goose" above) and falls back to the Paca avatar.
		return cliProvider ? ACP_PROVIDER_LOGOS[cliProvider] : undefined;
	}
	return llmProvider
		? LLM_PROVIDER_LOGOS[llmProvider.toLowerCase()]
		: undefined;
}

// ── Avatar resolution — the single priority chain ──────────────────────────────
//
// Every avatar in the app is rendered by <EntityAvatar>, which asks this module
// what to show. The chain lives only here:
//
//   human            uploaded avatar  -> initials
//   agent            uploaded avatar  -> provider logo -> Paca avatar
//   service account  uploaded avatar  -> Paca avatar
//
// The adapters (avatar-adapters.ts) map each API shape onto <EntityAvatar>'s
// props, so a call site is `<EntityAvatar {...memberAvatar(m)} />` and never
// re-derives the chain.

/** What kind of account an avatar belongs to; decides the fallback chain. */
export type AvatarSubject = "human" | "agent" | "service_account";

/** The provider fields that pick an agent's default (provider-logo) avatar. */
export interface AgentProviderInfo {
	agentType?: string | null;
	llmProvider?: string | null;
	acpProvider?: string | null;
	cliProvider?: string | null;
}

/** The Paca mark, the last-resort avatar for agents and service accounts. */
export const PACA_AVATAR_LIGHT = "/paca-logo.svg";
export const PACA_AVATAR_DARK = "/paca-logo-dark.svg";

/**
 * Resolves the image to show for an avatar, or undefined when the chain ends
 * in initials (humans only) or in the Paca mark (see EntityAvatar, which
 * draws the mark itself so it can follow the light/dark theme).
 */
export function resolveAvatarSrc(
	type: AvatarSubject,
	avatarUrl: string | null | undefined,
	agent?: AgentProviderInfo,
): string | undefined {
	if (avatarUrl) return stableSignedUrl(avatarUrl);
	if (type !== "agent" || !agent) return undefined;
	return lookupProviderLogo(
		agent.agentType ?? undefined,
		agent.llmProvider ?? undefined,
		agent.acpProvider,
		agent.cliProvider,
	);
}

export { isSignedUrl, SIGNED_URL_KEEP_MS } from "./avatar-url";

/** Props <EntityAvatar> takes from an API record (see avatar-adapters.ts). */
export interface AvatarIdentity {
	name: string;
	type: AvatarSubject;
	/** The account's own uploaded avatar; never a provider-logo default. */
	avatarUrl?: string | null;
	agent?: AgentProviderInfo;
}

export {
	agentAvatar,
	avatarSubjectOf,
	memberAvatar,
	notificationActorAvatar,
	projectAvatar,
	serviceAccountAvatar,
	userAvatar,
} from "./avatar-adapters";
