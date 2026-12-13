import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockPost, mockGet } = vi.hoisted(() => ({
	mockPost: vi.fn(),
	mockGet: vi.fn(),
}));

vi.mock("./api-client", () => ({
	apiClient: { instance: { post: mockPost, get: mockGet } },
}));

import { decideConsent, getConsent, isHttpUrl } from "./oauth-api";

describe("oauth-api", () => {
	beforeEach(() => vi.clearAllMocks());

	it("forwards the authorize query to the consent endpoint untouched", async () => {
		const info = { clientId: "c1", clientName: "Claude" };
		mockGet.mockResolvedValue({ data: { data: info } });

		const got = await getConsent("?client_id=c1&state=a%20b");

		expect(mockGet).toHaveBeenCalledWith(
			"/oauth/consent?client_id=c1&state=a%20b",
		);
		expect(got).toBe(info);
	});

	it("posts {query, approve} and returns redirectTo", async () => {
		mockPost.mockResolvedValue({
			data: { data: { redirectTo: "https://x/cb" } },
		});

		const to = await decideConsent("?client_id=c1", true);

		expect(mockPost).toHaveBeenCalledWith("/oauth/consent", {
			query: "?client_id=c1",
			approve: true,
		});
		expect(to).toBe("https://x/cb");
	});

	it.each([
		["https://claude.ai/api/mcp/auth_callback?code=1", true],
		["http://127.0.0.1:8080/cb", true],
		["javascript:alert(1)", false],
		["data:text/html,hi", false],
		["myapp://callback", false],
		["/relative", false],
		["", false],
	])("isHttpUrl(%s) is %s", (url, want) => {
		expect(isHttpUrl(url)).toBe(want);
	});
});
