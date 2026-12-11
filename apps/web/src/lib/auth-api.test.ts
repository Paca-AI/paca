import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockPost, mockGet } = vi.hoisted(() => ({
	mockPost: vi.fn(),
	mockGet: vi.fn(),
}));

vi.mock("./api-client", () => ({
	apiClient: {
		instance: {
			post: mockPost,
			get: mockGet,
		},
	},
}));

import {
	currentUserQueryOptions,
	getMe,
	login,
	logout,
	type User,
} from "./auth-api";

describe("auth-api", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("calls login endpoint with mapped payload", async () => {
		mockPost.mockResolvedValue({});

		await login("alice", "secret", true);

		expect(mockPost).toHaveBeenCalledWith("/auth/login", {
			username: "alice",
			password: "secret",
			remember_me: true,
		});
	});

	it("returns the challenge and its methods when a second factor is owed", async () => {
		mockPost.mockResolvedValue({
			data: {
				data: {
					mfa_required: true,
					mfa_challenge: "chal",
					mfa_methods: ["passkey"],
				},
			},
		});

		await expect(login("alice", "secret", false)).resolves.toEqual({
			challenge: "chal",
			methods: ["passkey"],
		});
	});

	it("assumes a code when the server names no methods", async () => {
		mockPost.mockResolvedValue({
			data: { data: { mfa_required: true, mfa_challenge: "chal" } },
		});

		await expect(login("alice", "secret", false)).resolves.toEqual({
			challenge: "chal",
			methods: ["totp"],
		});
	});

	it("calls logout endpoint", async () => {
		mockPost.mockResolvedValue({});

		await logout();

		expect(mockPost).toHaveBeenCalledWith("/auth/logout");
	});

	it("removes unsent comment drafts on logout, even when the request fails", async () => {
		window.localStorage.setItem("paca.comment-draft:u1:p1:t1", "{}");
		window.localStorage.setItem("paca:activity-filter", "all");
		mockPost.mockRejectedValue(new Error("offline"));

		await expect(logout()).rejects.toThrow("offline");

		expect(
			window.localStorage.getItem("paca.comment-draft:u1:p1:t1"),
		).toBeNull();
		expect(window.localStorage.getItem("paca:activity-filter")).toBe("all");
	});

	it("unwraps user payload from getMe response", async () => {
		const user: User = {
			id: "u1",
			username: "alice",
			full_name: "Alice Example",
			roles: [{ id: "r1", name: "admin" }],
			must_change_password: false,
			created_at: "2026-03-28T10:00:00.000Z",
		};
		mockGet.mockResolvedValue({
			data: {
				data: user,
				error_code: null,
				message: "ok",
			},
		});

		await expect(getMe()).resolves.toEqual(user);
		expect(mockGet).toHaveBeenCalledWith("/users/me");
	});

	it("resolves null on a 401 instead of throwing", async () => {
		mockGet.mockRejectedValue({
			isAxiosError: true,
			response: { status: 401 },
		});

		await expect(getMe()).resolves.toBeNull();
	});

	it("re-throws non-401 errors", async () => {
		const err = { isAxiosError: true, response: { status: 403 } };
		mockGet.mockRejectedValue(err);

		await expect(getMe()).rejects.toEqual(err);
	});

	it("exposes query options for current user", () => {
		expect(currentUserQueryOptions.queryKey).toEqual(["auth", "me"]);
		expect(currentUserQueryOptions.retry).toBe(false);
		expect(currentUserQueryOptions.staleTime).toBe(5 * 60 * 1000);
		expect(typeof currentUserQueryOptions.queryFn).toBe("function");
	});
});
