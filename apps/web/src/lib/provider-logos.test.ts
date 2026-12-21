import { describe, expect, it } from "vitest";
import { isSignedUrlNearExpiry } from "./avatar-url";
import {
	agentAvatar,
	memberAvatar,
	notificationActorAvatar,
	resolveAvatarSrc,
	serviceAccountAvatar,
	stableSignedUrl,
} from "./provider-logos";

describe("resolveAvatarSrc", () => {
	it("prefers an uploaded avatar for every kind of account", () => {
		const agent = { agentType: "llm", llmProvider: "openai" };
		expect(resolveAvatarSrc("agent", "https://x/a.png", agent)).toBe(
			"https://x/a.png",
		);
		expect(resolveAvatarSrc("service_account", "https://x/a.png")).toBe(
			"https://x/a.png",
		);
		expect(resolveAvatarSrc("human", "https://x/a.png")).toBe(
			"https://x/a.png",
		);
	});

	it("falls back to the provider logo for an agent without an upload", () => {
		expect(
			resolveAvatarSrc("agent", null, {
				agentType: "llm",
				llmProvider: "OpenAI",
			}),
		).toBe("/provider-logos/openai.svg");
		expect(
			resolveAvatarSrc("agent", undefined, {
				agentType: "acp",
				acpProvider: "claude-code",
			}),
		).toBe("/provider-logos/claude-code.svg");
		expect(
			resolveAvatarSrc("agent", undefined, {
				agentType: "provider_cli",
				cliProvider: "codex",
			}),
		).toBe("/provider-logos/codex.svg");
		expect(
			resolveAvatarSrc("agent", null, {
				agentType: "llm",
				llmProvider: "opencode",
			}),
		).toBe("/provider-logos/opencode.svg");
		expect(
			resolveAvatarSrc("agent", null, {
				agentType: "llm",
				llmProvider: "opencode_go",
			}),
		).toBe("/provider-logos/opencode.svg");
	});

	it("returns no image for an unmapped provider, a service account or a human", () => {
		// EntityAvatar renders the Paca mark / initials for these.
		expect(
			resolveAvatarSrc("agent", null, {
				agentType: "llm",
				llmProvider: "custom",
			}),
		).toBeUndefined();
		expect(resolveAvatarSrc("service_account", null)).toBeUndefined();
		expect(resolveAvatarSrc("human", null)).toBeUndefined();
	});
});

describe("avatar adapters", () => {
	it("maps member_type onto the avatar subject", () => {
		const base = { full_name: "A", username: "a" };
		expect(memberAvatar({ ...base, member_type: "agent" }).type).toBe("agent");
		expect(memberAvatar({ ...base, member_type: "service_account" }).type).toBe(
			"service_account",
		);
		expect(memberAvatar({ ...base, member_type: "human" }).type).toBe("human");
		expect(memberAvatar(base).type).toBe("human");
	});

	it("keeps provider logos out of avatarUrl so uploads stay removable", () => {
		const identity = agentAvatar({
			name: "Bot",
			avatar_url: null,
			avatar_thumb_url: null,
			agent_type: "llm",
			llm_provider: "openai",
		} as Parameters<typeof agentAvatar>[0]);
		expect(identity.avatarUrl).toBeNull();
		expect(serviceAccountAvatar({ name: "CI" }).type).toBe("service_account");
	});

	it("maps a notification actor, including provider_cli agents", () => {
		const identity = notificationActorAvatar({
			actor_full_name: "",
			actor_username: "bot",
			actor_avatar_thumb_url: null,
			actor_member_type: "agent",
			actor_agent_type: "provider_cli",
			actor_agent_cli_provider: "codex",
		} as Parameters<typeof notificationActorAvatar>[0]);
		expect(identity.name).toBe("bot");
		expect(identity.type).toBe("agent");
		expect(
			resolveAvatarSrc(identity.type, identity.avatarUrl, identity.agent),
		).toBe("/provider-logos/codex.svg");
	});
});

describe("stableSignedUrl", () => {
	const signed = (path: string, sig: string) =>
		`http://h/${path}?X-Amz-Date=${sig}&X-Amz-Signature=${sig}`;

	it("keeps the first URL while the same avatar is re-signed", () => {
		const first = signed("avatars/u1/full.png", "a");
		expect(stableSignedUrl(first, 0)).toBe(first);
		expect(stableSignedUrl(signed("avatars/u1/full.png", "b"), 60_000)).toBe(
			first,
		);
		expect(resolveAvatarSrc("human", signed("avatars/u1/full.png", "c"))).toBe(
			resolveAvatarSrc("human", signed("avatars/u1/full.png", "d")),
		);
	});

	it("follows a new upload, a different avatar, and an old signature", () => {
		const first = signed("avatars/u2/one.png", "a");
		stableSignedUrl(first, 0);
		const other = signed("avatars/u2/two.png", "a");
		expect(stableSignedUrl(other, 1)).toBe(other);
		const renewed = signed("avatars/u2/one.png", "z");
		expect(stableSignedUrl(renewed, 21 * 60 * 1000)).toBe(renewed);
	});

	it("does not replace the kept URL with an older-signed one", () => {
		const at = (d: string) =>
			`http://h/avatars/u3/full.png?X-Amz-Date=${d}&X-Amz-Signature=x${d}`;
		const fresh = at("20260101T010000Z");
		stableSignedUrl(fresh, 0);
		expect(stableSignedUrl(at("20260101T000000Z"), 25 * 60 * 1000)).toBe(fresh);
		const newer = at("20260101T010500Z");
		expect(stableSignedUrl(newer, 26 * 60 * 1000)).toBe(newer);
	});

	it("leaves unsigned URLs alone", () => {
		expect(stableSignedUrl("/uploads/a.png?v=1")).toBe("/uploads/a.png?v=1");
	});

	it("does not let a stale cached URL restart the keep window for a newer signature", () => {
		const t0 = Date.parse("2026-01-01T08:00:00Z");
		const aws = (ms: number) =>
			new Date(ms)
				.toISOString()
				.replace(/[-:]/g, "")
				.replace(/\.\d{3}Z$/, "Z");
		const signedAt = (ms: number, sig: string) =>
			`http://h/avatars/u4.png?X-Amz-Date=${aws(ms)}&X-Amz-Expires=3600&X-Amz-Signature=${sig}`;
		const old = signedAt(t0, "old");
		expect(stableSignedUrl(old, t0)).toBe(old);

		// A newer signature arriving inside the keep window keeps the old src.
		expect(stableSignedUrl(signedAt(t0 + 60_000, "early"), t0 + 61_000)).toBe(
			old,
		);

		// A quarter of the way past the keep window, cached query data still
		// carries the old URL. Seeing it must not extend its keep window.
		const t40 = t0 + 40 * 60 * 1000;
		expect(stableSignedUrl(old, t40)).toBe(old);

		const fresh = signedAt(t40, "fresh");
		expect(stableSignedUrl(fresh, t40 + 1000)).toBe(fresh);
	});

	it("does not serve or cache an expired URL over a fresh one", () => {
		const t0 = Date.parse("2026-01-01T08:00:00Z");
		const aws = (ms: number) =>
			new Date(ms)
				.toISOString()
				.replace(/[-:]/g, "")
				.replace(/\.\d{3}Z$/, "Z");
		const signedAt = (ms: number, sig: string) =>
			`http://h/avatars/u5.png?X-Amz-Date=${aws(ms)}&X-Amz-Expires=3600&X-Amz-Signature=${sig}`;
		const old = signedAt(t0, "old");
		expect(stableSignedUrl(old, t0)).toBe(old);

		const expiredAt = t0 + 70 * 60 * 1000;
		expect(stableSignedUrl(old, expiredAt)).toBe(old);
		const fresh = signedAt(expiredAt, "fresh");
		expect(stableSignedUrl(fresh, expiredAt + 1000)).toBe(fresh);
		expect(isSignedUrlNearExpiry(old, expiredAt)).toBe(true);
		expect(isSignedUrlNearExpiry(fresh, expiredAt + 1000)).toBe(false);
	});

	it("evicts old signed URLs without clearing fresh ones", () => {
		const now = Date.parse("2026-01-01T08:00:00Z");
		const opaque = (path: string, sig: string) =>
			`http://h/${path}?X-Amz-Date=notadate&X-Amz-Signature=${sig}`;
		const kept = opaque("avatars/keep.png", "a");
		stableSignedUrl(kept, now);
		for (let i = 0; i < 499; i++) {
			stableSignedUrl(opaque(`avatars/fill-${i}.png`, "a"), now);
		}
		// Keep the visible avatar hot, then add another entry at capacity.
		stableSignedUrl(kept, now + 1);
		stableSignedUrl(opaque("avatars/extra.png", "a"), now + 2);
		const refreshed = opaque("avatars/keep.png", "b");
		expect(stableSignedUrl(refreshed, now + 3)).toBe(kept);
	});
});
