import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderWithQueries } from "@/test/render-with-queries";

const api = vi.hoisted(() => ({
	exportConfigBundle: vi.fn(),
	downloadConfigBundle: vi.fn(),
}));

vi.mock("@/lib/config-bundle-api", () => ({
	exportConfigBundle: api.exportConfigBundle,
	downloadConfigBundle: api.downloadConfigBundle,
}));

import { ExportAutomationBundleButton } from "./export-automation-bundle-button";

describe("ExportAutomationBundleButton", () => {
	it("exports the automation and downloads the returned bundle", async () => {
		const user = userEvent.setup();
		const bundle = { schema: "paca.config/v1", resources: [] };
		api.exportConfigBundle.mockResolvedValue(bundle);

		renderWithQueries(
			<ExportAutomationBundleButton
				projectId="proj-1"
				automationId="auto-1"
				automationName="Notify / Triage"
			/>,
		);

		await user.click(screen.getByRole("button", { name: "Export" }));

		await waitFor(() =>
			expect(api.downloadConfigBundle).toHaveBeenCalledWith(
				bundle,
				"paca-automation-Notify-Triage.json",
			),
		);
		expect(api.exportConfigBundle).toHaveBeenCalledWith("proj-1", {
			automation_ids: ["auto-1"],
		});
	});
});
