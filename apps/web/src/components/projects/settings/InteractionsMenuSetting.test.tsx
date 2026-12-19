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
import { InteractionsMenuSetting } from "./InteractionsMenuSetting";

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
			<InteractionsMenuSetting projectId={project.id} canEdit={canEdit} />
		</QueryClientProvider>,
	);
}

/** The section names, top to bottom, without their position number. */
const sections = () =>
	screen
		.getAllByRole("listitem")
		.map((item) => item.textContent?.replace(/^\d+/, ""));

beforeEach(() => {
	vi.resetAllMocks();
});
afterEach(cleanup);

describe("InteractionsMenuSetting", () => {
	it("lists the sections in the default order for a project that never set one", () => {
		renderSetting(true);
		expect(sections()).toEqual([
			"Timeline",
			"Product Backlog",
			"Open sprints",
			"Draft Sprints",
			"Completed Sprints",
		]);
		expect(
			screen.getByRole("button", { name: "Move Timeline up" }),
		).toBeDisabled();
		expect(
			screen.getByRole("button", { name: "Move Completed Sprints down" }),
		).toBeDisabled();
	});

	it("saves a move while keeping the project's other settings", async () => {
		updateProject.mockResolvedValue(project);
		renderSetting(true);

		await userEvent
			.setup()
			.click(screen.getByRole("button", { name: "Move Open sprints up" }));

		await waitFor(() =>
			expect(updateProject).toHaveBeenCalledWith(project.id, {
				settings: {
					enforce_blocking_links: true,
					interactions_menu: {
						order: [
							"timeline",
							"open_sprints",
							"backlog",
							"planned_sprints",
							"completed_sprints",
						],
					},
				},
			}),
		);
	});

	it("shows the saved order and is read-only without edit rights", () => {
		renderSetting(false, {
			interactions_menu: { order: ["open_sprints", "backlog"] },
		});
		expect(sections().slice(0, 3)).toEqual([
			"Open sprints",
			"Product Backlog",
			"Timeline",
		]);
		for (const button of screen.getAllByRole("button")) {
			expect(button).toBeDisabled();
		}
	});

	it("marks the sections of hidden pages and keeps them movable", () => {
		renderSetting(true, { pages: { hidden: ["timeline", "sprints"] } });
		expect(sections()).toEqual([
			"TimelineHidden",
			"Product Backlog",
			"Open sprintsHidden",
			"Draft SprintsHidden",
			"Completed SprintsHidden",
		]);
		expect(
			screen.getByRole("button", { name: "Move Timeline down" }),
		).toBeEnabled();
	});
});
