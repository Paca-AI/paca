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
const { notifyError } = vi.hoisted(() => ({ notifyError: vi.fn() }));
vi.mock("@/lib/notify", () => ({ notifyError }));

import { projectQueryOptions } from "@/lib/project-api";
import { ProjectPagesSetting } from "./ProjectPagesSetting";

const project = {
	id: "project-1",
	name: "Ops",
	description: "",
	task_id_prefix: "OPS",
	settings: { start_page: "backlog" },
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
			<ProjectPagesSetting projectId={project.id} canEdit={canEdit} />
		</QueryClientProvider>,
	);
}

const toggle = (name: string) =>
	screen.getByRole("switch", { name: `Show ${name} in the sidebar` });

beforeEach(() => {
	vi.resetAllMocks();
});
afterEach(cleanup);

describe("ProjectPagesSetting", () => {
	it("shows every page for a project that never chose", () => {
		renderSetting(true);
		const switches = screen.getAllByRole("switch");
		expect(switches.map((s) => s.getAttribute("aria-label"))).toEqual([
			"Show Timeline in the sidebar",
			"Show Product Backlog in the sidebar",
			"Show Sprints in the sidebar",
			"Show Documentation in the sidebar",
			"Show Files in the sidebar",
		]);
		for (const s of switches) expect(s).toBeChecked();
	});

	it("hides a page while keeping the project's other settings", async () => {
		updateProject.mockResolvedValue(project);
		renderSetting(true, {
			start_page: "backlog",
			pages: { hidden: ["files"] },
		});
		expect(toggle("Files")).not.toBeChecked();

		await userEvent.setup().click(toggle("Timeline"));

		await waitFor(() =>
			expect(updateProject).toHaveBeenCalledWith(project.id, {
				settings: {
					start_page: "backlog",
					pages: { hidden: ["timeline", "files"] },
				},
			}),
		);
	});

	it("shows a hidden page again", async () => {
		updateProject.mockResolvedValue(project);
		renderSetting(true, { pages: { hidden: ["docs", "sprints"] } });

		await userEvent.setup().click(toggle("Documentation"));

		await waitFor(() =>
			expect(updateProject).toHaveBeenCalledWith(project.id, {
				settings: { pages: { hidden: ["sprints"] } },
			}),
		);
	});

	it("ignores a hidden value it does not know", () => {
		renderSetting(true, { pages: { hidden: ["board", 3] } });
		for (const s of screen.getAllByRole("switch")) expect(s).toBeChecked();
	});

	it("reports a failed save", async () => {
		const error = new Error("PROJECT_SETTINGS_INVALID");
		updateProject.mockRejectedValue(error);
		renderSetting(true);

		await userEvent.setup().click(toggle("Files"));

		await waitFor(() =>
			expect(notifyError).toHaveBeenCalledWith(
				error,
				"Couldn't update this setting.",
			),
		);
	});

	it("shows the saved state and is read-only without edit rights", async () => {
		renderSetting(false, { pages: { hidden: ["backlog"] } });
		expect(toggle("Product Backlog")).not.toBeChecked();
		expect(toggle("Timeline")).toBeChecked();

		await userEvent.setup().click(toggle("Timeline"));

		expect(updateProject).not.toHaveBeenCalled();
		expect(toggle("Timeline")).toBeChecked();
	});
});
