import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockPost } = vi.hoisted(() => ({ mockPost: vi.fn() }));

vi.mock("./api-client", () => ({
	apiClient: { instance: { post: mockPost } },
}));

import {
	applyConfigBundle,
	exportAgentsBundle,
	exportConfigBundle,
	previewConfigBundle,
} from "./config-bundle-api";

function ok<T>(data: T) {
	return { data: { data, success: true } };
}

describe("config-bundle-api", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("posts agent ids to export and returns the bundle", async () => {
		const bundle = {
			schema: "paca.config/v1",
			resources: [],
		};
		mockPost.mockResolvedValue(ok(bundle));

		await expect(exportAgentsBundle("proj-1", ["agent-1"])).resolves.toEqual(
			bundle,
		);

		expect(mockPost).toHaveBeenCalledWith(
			"/projects/proj-1/config-bundles/export",
			{ agent_ids: ["agent-1"] },
		);
	});

	it("posts automation ids to export", async () => {
		const bundle = { schema: "paca.config/v1", resources: [] };
		mockPost.mockResolvedValue(ok(bundle));

		await expect(
			exportConfigBundle("proj-1", { automation_ids: ["auto-1"] }),
		).resolves.toEqual(bundle);
		expect(mockPost).toHaveBeenCalledWith(
			"/projects/proj-1/config-bundles/export",
			{ automation_ids: ["auto-1"] },
		);
	});

	it("posts the import options to preview", async () => {
		const preview = { can_apply: true, resources: [] };
		mockPost.mockResolvedValue(ok(preview));
		const input = {
			bundle: "{}",
			role_ids: ["role-1"],
			default_environment_id: "env-1",
		};

		await expect(previewConfigBundle("proj-1", input)).resolves.toEqual(
			preview,
		);

		expect(mockPost).toHaveBeenCalledWith(
			"/projects/proj-1/config-bundles/preview",
			input,
		);
	});

	it("posts the import options to apply", async () => {
		const result = {
			agents: [{ id: "agent-1", handle: "bot", name: "Bot" }],
		};
		mockPost.mockResolvedValue(ok(result));
		const input = {
			bundle: "{}",
			handle_overrides: { bot: "bot-2" },
			role_ids: ["role-1"],
		};

		await expect(applyConfigBundle("proj-1", input)).resolves.toEqual(result);

		expect(mockPost).toHaveBeenCalledWith(
			"/projects/proj-1/config-bundles/apply",
			input,
		);
	});
});
