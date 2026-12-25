import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { MemberDirectory } from "./member-directory";
import type { ProjectMember } from "./project-api";

class InspectableDirectory extends MemberDirectory {
	peekMember(id: string): ProjectMember | undefined {
		return this.peek(id);
	}
}

const member = (avatarUrl: string): ProjectMember =>
	({
		id: "m1",
		project_id: "p",
		user_id: "u1",
		roles: [],
		group_roles: [],
		username: "alice",
		full_name: "Alice",
		description: "",
		avatar_url: avatarUrl,
	}) as ProjectMember;

const signed = (date: string, sig: string) =>
	`http://h/a.png?X-Amz-Date=${date}&X-Amz-Expires=3600&X-Amz-Signature=${sig}`;

describe("MemberDirectory avatar URL freshness", () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	it("does not let an older seed replace a fresher cached avatar URL", () => {
		vi.setSystemTime(new Date("2026-01-01T09:00:00Z"));
		const dir = new InspectableDirectory("p");
		const old = signed("20260101T090000Z", "old");
		dir.seed([member(old)]);

		vi.setSystemTime(new Date("2026-01-01T09:21:00Z"));
		const fresh = signed("20260101T092100Z", "fresh");
		dir.seed([member(fresh)]);
		const listener = vi.fn();
		dir.subscribe(listener);

		// Past the keep window, a stale task embed still carries the old URL.
		vi.setSystemTime(new Date("2026-01-01T09:42:00Z"));
		dir.seed([member(old)]);
		expect(listener).not.toHaveBeenCalled();
		expect(dir.peekMember("m1")?.avatar_url).toBe(fresh);
	});

	it("ignores repeated identical near-expiry URLs without notifying", () => {
		vi.setSystemTime(new Date("2026-01-01T09:57:00Z"));
		const dir = new InspectableDirectory("p");
		const expiring = signed("20260101T090000Z", "old");
		dir.seed([member(expiring)]);
		const listener = vi.fn();
		dir.subscribe(listener);

		dir.seed([member(expiring)]);
		expect(listener).not.toHaveBeenCalled();
		expect(dir.peekMember("m1")?.avatar_url).toBe(expiring);
	});
});
