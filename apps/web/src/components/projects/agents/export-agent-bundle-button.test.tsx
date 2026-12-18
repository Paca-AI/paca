import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderWithQueries } from "@/test/render-with-queries";

const api = vi.hoisted(() => ({
	exportAgentsBundle: vi.fn(),
	downloadConfigBundle: vi.fn(),
}));

vi.mock("@/lib/config-bundle-api", () => ({
	exportAgentsBundle: api.exportAgentsBundle,
	downloadConfigBundle: api.downloadConfigBundle,
}));

import { ExportAgentBundleButton } from "./export-agent-bundle-button";

describe("ExportAgentBundleButton", () => {
	it("exports the agent and downloads the returned bundle", async () => {
		const user = userEvent.setup();
		const bundle = { schema: "paca.config/v1", resources: [] };
		api.exportAgentsBundle.mockResolvedValue(bundle);

		renderWithQueries(
			<ExportAgentBundleButton
				projectId="proj-1"
				agentId="agent-1"
				agentHandle="reviewer"
			/>,
		);

		await user.click(screen.getByRole("button", { name: "Export" }));

		await waitFor(() =>
			expect(api.downloadConfigBundle).toHaveBeenCalledWith(
				bundle,
				"paca-agent-reviewer.json",
			),
		);
		expect(api.exportAgentsBundle).toHaveBeenCalledWith("proj-1", ["agent-1"]);
	});
});
