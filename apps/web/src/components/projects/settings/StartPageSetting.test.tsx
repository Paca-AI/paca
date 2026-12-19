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
import { StartPageSetting } from "./StartPageSetting";

const project = {
	id: "project-1",
	name: "Ops",
	description: "",
	task_id_prefix: "OPS",
	settings: { enforce_blocking_links: true },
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
			<StartPageSetting projectId={project.id} canEdit={canEdit} />
		</QueryClientProvider>,
	);
}

const select = () => screen.getByRole("combobox", { name: /start page/i });

beforeEach(() => {
	vi.resetAllMocks();
});
afterEach(cleanup);

describe("StartPageSetting", () => {
	it("shows Timeline for a project that never chose", () => {
		renderSetting(true);
		expect(select()).toHaveValue("timeline");
		expect(
			screen.getAllByRole("option").map((option) => option.textContent),
		).toEqual([
			"Timeline",
			"Open sprint, or the backlog when there is none",
			"Product Backlog",
		]);
	});

	it("saves the chosen page while keeping the project's other settings", async () => {
		updateProject.mockResolvedValue(project);
		renderSetting(true);

		await userEvent.setup().selectOptions(select(), "sprint");

		await waitFor(() =>
			expect(updateProject).toHaveBeenCalledWith(project.id, {
				settings: { enforce_blocking_links: true, start_page: "sprint" },
			}),
		);
	});

	it("shows the saved page and is read-only without edit rights", () => {
		renderSetting(false, { start_page: "backlog" });
		expect(select()).toHaveValue("backlog");
		expect(select()).toBeDisabled();
	});
});
