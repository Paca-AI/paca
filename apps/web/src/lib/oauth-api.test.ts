import { beforeEach, describe, expect, it, vi } from "vitest";

const http = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

import { decideConsent, getConsent } from "./oauth-api";

const AGENT = "0b0e2f57-6a3b-4f3e-9d0c-0d6c1d4a9a11";
const PROJECT = "7a1c9a52-4f0e-4a3c-8f7a-6a1f6d2b3c44";

beforeEach(() => {
	vi.clearAllMocks();
	http.get.mockResolvedValue({ data: { data: {} } });
	http.post.mockResolvedValue({ data: { data: { redirectTo: "x" } } });
});

describe("consent paths", () => {
	it.each([
		["?scope=mcp&client_id=c", "/oauth/consent"],
		[
			`?scope=agent+offline_access&agent_id=${AGENT}`,
			`/admin/agents/${AGENT}/oauth-consent`,
		],
		[
			`?scope=agent&agent_id=${AGENT}&project_id=${PROJECT}`,
			`/projects/${PROJECT}/agents/${AGENT}/oauth-consent`,
		],
	])("reads and approves %s at %s", async (search, path) => {
		await getConsent(search);
		await decideConsent(search, true);

		expect(http.get).toHaveBeenCalledWith(`${path}${search}`);
		expect(http.post).toHaveBeenCalledWith(path, {
			query: search,
			approve: true,
		});
	});

	// Turning a request down needs no right on the agent.
	it("denies an agent request on the general route", async () => {
		const search = `?scope=agent&agent_id=${AGENT}`;
		await decideConsent(search, false);

		expect(http.post).toHaveBeenCalledWith("/oauth/consent", {
			query: search,
			approve: false,
		});
	});

	it.each([
		"?scope=agent",
		"?scope=agent&agent_id=../../users",
		`?scope=agent&agent_id=${AGENT}&project_id=..%2F..`,
	])("sends nothing for %s", async (search) => {
		await expect(getConsent(search)).rejects.toThrow();
		await expect(decideConsent(search, true)).rejects.toThrow();

		expect(http.get).not.toHaveBeenCalled();
		expect(http.post).not.toHaveBeenCalled();
	});
});
