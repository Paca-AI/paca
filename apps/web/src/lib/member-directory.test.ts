import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { MemberDirectory } from "./member-directory";
import * as projectApi from "./project-api";

const member = (over: Partial<projectApi.ProjectMember>) =>
	({
		id: "m1",
		project_id: "p",
		user_id: "u1",
		roles: [],
		username: "alice",
		full_name: "Alice",
		...over,
	}) as projectApi.ProjectMember;

const page = (items: projectApi.ProjectMember[]) => ({
	items,
	page_size: 100,
	next_cursor: null,
	total_count: items.length,
});

describe("MemberDirectory", () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	it("batches ids asked for together into one request and resolves both id kinds", async () => {
		const spy = vi
			.spyOn(projectApi, "listProjectMembers")
			.mockResolvedValue(page([member({})]));
		const dir = new MemberDirectory("p");

		expect(dir.get("m1")).toBeUndefined();
		expect(dir.get("u1")).toBeUndefined();
		expect(dir.get("m1")).toBeUndefined(); // no duplicate request while pending
		await vi.runAllTimersAsync();

		expect(spy).toHaveBeenCalledTimes(1);
		expect(spy.mock.calls[0][1]?.ids).toEqual(["m1", "u1"]);
		expect(dir.get("m1")?.username).toBe("alice");
		expect(dir.get("u1")?.username).toBe("alice");
	});

	it("caches ids that are not members and does not ask again", async () => {
		const spy = vi
			.spyOn(projectApi, "listProjectMembers")
			.mockResolvedValue(page([]));
		const dir = new MemberDirectory("p");
		dir.get("gone");
		await vi.runAllTimersAsync();
		expect(dir.get("gone")).toBeUndefined();
		await vi.runAllTimersAsync();
		expect(spy).toHaveBeenCalledTimes(1);
	});

	it("notifies subscribers when a batch lands", async () => {
		vi.spyOn(projectApi, "listProjectMembers").mockResolvedValue(
			page([member({})]),
		);
		const dir = new MemberDirectory("p");
		const listener = vi.fn();
		dir.subscribe(listener);
		dir.get("m1");
		await vi.runAllTimersAsync();
		expect(listener).toHaveBeenCalled();
	});

	it("notifies subscribers when an id first settles as missing, not when a lookup changes nothing", async () => {
		const spy = vi
			.spyOn(projectApi, "listProjectMembers")
			.mockResolvedValue(page([member({})]));
		const dir = new MemberDirectory("p");
		dir.seed([member({})]);
		const listener = vi.fn();
		dir.subscribe(listener);

		// Not a member: `get` answered undefined before the lookup and still
		// does, but the id has now settled (`isResolved` flips), so
		// subscribers rendering a fallback for missing ids are told once.
		spy.mockResolvedValueOnce(page([]));
		dir.get("gone");
		await vi.runAllTimersAsync();
		// A read that only confirms the cached record (here: asked for by its
		// other id, which the seed already stored) fetches nothing.
		dir.get("u1");
		await vi.runAllTimersAsync();
		// A failed lookup.
		spy.mockRejectedValueOnce(new Error("boom"));
		dir.get("down");
		await vi.runAllTimersAsync();

		expect(spy).toHaveBeenCalledTimes(2);
		// Only the first-time miss notified (see above); the cached
		// confirmation and the failed lookup changed nothing subscribers read.
		expect(listener).toHaveBeenCalledTimes(1);
	});

	it("notifies subscribers when a member they could read is gone", async () => {
		vi.setSystemTime(new Date("2026-01-01T00:00:00Z"));
		const spy = vi
			.spyOn(projectApi, "listProjectMembers")
			.mockResolvedValue(page([member({})]));
		const dir = new MemberDirectory("p");
		dir.get("m1");
		await vi.runAllTimersAsync();
		expect(dir.get("m1")?.username).toBe("alice");

		const listener = vi.fn();
		dir.subscribe(listener);
		spy.mockResolvedValue(page([]));
		// Past the freshness window, the next read looks it up again.
		vi.setSystemTime(new Date("2026-01-01T00:06:00Z"));
		dir.get("m1");
		await vi.runAllTimersAsync();

		expect(listener).toHaveBeenCalledTimes(1);
		expect(dir.get("m1")).toBeUndefined();
	});

	it("retries failed lookups only after the retry delay", async () => {
		const spy = vi
			.spyOn(projectApi, "listProjectMembers")
			.mockRejectedValueOnce(new Error("boom"))
			.mockResolvedValue(page([member({})]));
		const dir = new MemberDirectory("p");
		dir.get("m1");
		await vi.runAllTimersAsync();
		dir.get("m1");
		await vi.runAllTimersAsync();
		expect(spy).toHaveBeenCalledTimes(1);

		vi.advanceTimersByTime(16_000);
		dir.get("m1");
		await vi.runAllTimersAsync();
		expect(spy).toHaveBeenCalledTimes(2);
		expect(dir.get("m1")?.username).toBe("alice");
	});

	it("refetches in-use ids after invalidate", async () => {
		const spy = vi
			.spyOn(projectApi, "listProjectMembers")
			.mockResolvedValue(page([member({})]));
		const dir = new MemberDirectory("p");
		dir.get("m1");
		await vi.runAllTimersAsync();
		dir.invalidate();
		dir.get("m1");
		await vi.runAllTimersAsync();
		expect(spy).toHaveBeenCalledTimes(2);
	});

	it("does not notify or swap the record when a seed only carries a re-signed avatar URL", () => {
		const signed = (sig: string) =>
			member({
				avatar_url: `http://h/avatars/u1/full.png?X-Amz-Date=${sig}&X-Amz-Signature=${sig}`,
			});
		const dir = new MemberDirectory("p");
		const listener = vi.fn();
		dir.subscribe(listener);

		dir.seed([signed("aaa")]);
		expect(listener).toHaveBeenCalledTimes(1);
		const first = dir.get("m1");

		// Every page of tasks re-signs the same avatar.
		dir.seed([signed("bbb")]);
		expect(listener).toHaveBeenCalledTimes(1);
		expect(dir.get("m1")).toBe(first);

		// A real change still goes through.
		dir.seed([{ ...signed("ccc"), full_name: "Alice B" }]);
		expect(listener).toHaveBeenCalledTimes(2);
		expect(dir.get("m1")?.full_name).toBe("Alice B");
	});

	it("keeps a known member's roles and description when a task embed (which has neither) re-seeds it", () => {
		const dir = new MemberDirectory("p");
		const listener = vi.fn();
		dir.subscribe(listener);
		const roles = [{ id: "r1", name: "Admin" }];
		const description = "Owns the billing service";
		const group_roles = [{ id: "r2", name: "Viewer" }];
		// What the API embeds in a task: no roles, description blanked.
		const embed = (over: Partial<projectApi.ProjectMember> = {}) =>
			member({ roles: [], group_roles: [], description: "", ...over });

		dir.seed([member({ roles, group_roles, description })]);
		expect(listener).toHaveBeenCalledTimes(1);
		const full = dir.get("m1");

		// Pages of tasks and pages of members keep arriving in turn.
		dir.seedEmbedded([embed()]);
		dir.seed([member({ roles, group_roles, description })]);
		dir.seedEmbedded([embed()]);
		expect(listener).toHaveBeenCalledTimes(1);
		expect(dir.get("m1")).toBe(full);

		// What an embed does carry still goes through.
		dir.seedEmbedded([embed({ full_name: "Alice B" })]);
		expect(listener).toHaveBeenCalledTimes(2);
		expect(dir.get("m1")?.full_name).toBe("Alice B");
		expect(dir.get("m1")?.roles).toEqual(roles);
		expect(dir.get("m1")?.group_roles).toEqual(group_roles);
		expect(dir.get("m1")?.description).toBe(description);

		// A member not known yet is taken as embedded.
		dir.seedEmbedded([member({ id: "m2", user_id: "u2", roles: [] })]);
		expect(dir.get("m2")?.roles).toEqual([]);
	});

	it("takes a re-signed avatar URL once the kept one is old", () => {
		vi.setSystemTime(new Date("2026-01-01T00:00:00Z"));
		const dir = new MemberDirectory("p");
		const url = (sig: string) =>
			member({ avatar_url: `http://h/a.png?X-Amz-Signature=${sig}` });
		dir.seed([url("old")]);

		vi.setSystemTime(new Date("2026-01-01T00:30:00Z"));
		dir.seed([url("new")]);
		expect(dir.get("m1")?.avatar_url).toContain("Signature=new");
	});

	it("replaces a kept avatar URL before its signature expires", () => {
		vi.setSystemTime(new Date("2026-01-01T09:40:00Z"));
		const dir = new MemberDirectory("p");
		const url = (date: string, sig: string) =>
			member({
				avatar_url: `http://h/a.png?X-Amz-Date=${date}&X-Amz-Expires=3600&X-Amz-Signature=${sig}`,
			});
		dir.seed([url("20260101T090000Z", "old")]);
		const listener = vi.fn();
		dir.subscribe(listener);

		// Seed happened 16m ago (inside the keep window), but the URL expires
		// in 4m, inside the 5m expiry safety margin: take the fresh one now.
		vi.setSystemTime(new Date("2026-01-01T09:56:00Z"));
		dir.seed([url("20260101T095600Z", "new")]);
		expect(listener).toHaveBeenCalledTimes(1);
		expect(dir.get("m1")?.avatar_url).toContain("Signature=new");
	});
});
