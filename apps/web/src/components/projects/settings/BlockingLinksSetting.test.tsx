import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { updateProject } = vi.hoisted(() => ({ updateProject: vi.fn() }));
vi.mock("@/lib/project-api", async () => ({
	...(await vi.importActual<typeof import("@/lib/project-api")>(
		"@/lib/project-api",
	)),
	updateProject,
}));

import { projectQueryOptions } from "@/lib/project-api";
import { BlockingLinksSetting } from "./BlockingLinksSetting";

const project = {
	id: "project-1",
	name: "Ops",
	description: "",
	task_id_prefix: "OPS",
	settings: { jev: { autofill: true } },
	jev_configured: false,
	jev_base_url: "",
	jev_model: "",
	created_at: "2026-01-01T00:00:00Z",
};

function renderSetting(
	canEdit: boolean,
	settings: Record<string, unknown> = project.settings,
) {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Infinity },
			mutations: { retry: false },
		},
	});
	client.setQueryData(projectQueryOptions(project.id).queryKey, {
		...project,
		settings,
	});
	render(
		<QueryClientProvider client={client}>
			<BlockingLinksSetting projectId={project.id} canEdit={canEdit} />
		</QueryClientProvider>,
	);
}

beforeEach(() => {
	vi.resetAllMocks();
});
afterEach(cleanup);

describe("BlockingLinksSetting", () => {
	it("turns enforcement on while keeping the project's other settings", async () => {
		updateProject.mockResolvedValue({
			...project,
			settings: { ...project.settings, enforce_blocking_links: true },
		});
		renderSetting(true);
		const toggle = screen.getByRole("switch", {
			name: /finish blocking tasks first/i,
		});
		expect(toggle).not.toBeChecked();

		await userEvent.setup().click(toggle);

		await waitFor(() =>
			expect(updateProject).toHaveBeenCalledWith(project.id, {
				settings: { jev: { autofill: true }, enforce_blocking_links: true },
			}),
		);
	});

	it("shows the saved state and is read-only without edit rights", async () => {
		renderSetting(false, { enforce_blocking_links: true });
		const toggle = screen.getByRole("switch", {
			name: /finish blocking tasks first/i,
		});
		expect(toggle).toBeChecked();

		await userEvent.setup().click(toggle);

		expect(updateProject).not.toHaveBeenCalled();
		expect(toggle).toBeChecked();
	});
});
