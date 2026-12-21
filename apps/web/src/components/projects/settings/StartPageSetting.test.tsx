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
const openOptions = async () => {
	await userEvent.setup().click(select());
	return screen.findAllByRole("option");
};

beforeEach(() => {
	vi.resetAllMocks();
});
afterEach(cleanup);

describe("StartPageSetting", () => {
	it("shows Timeline for a project that never chose", async () => {
		renderSetting(true);
		expect(select()).toHaveTextContent("Timeline");
		expect((await openOptions()).map((option) => option.textContent)).toEqual([
			"Timeline",
			"Open sprint, or the backlog when there is none",
			"Product Backlog",
		]);
	});

	it("saves the chosen page while keeping the project's other settings", async () => {
		updateProject.mockResolvedValue(project);
		renderSetting(true);

		const options = await openOptions();
		await userEvent.setup().click(options[1]);

		await waitFor(() =>
			expect(updateProject).toHaveBeenCalledWith(project.id, {
				settings: { enforce_blocking_links: true, start_page: "sprint" },
			}),
		);
	});

	it("shows the saved page and is read-only without edit rights", () => {
		renderSetting(false, { start_page: "backlog" });
		expect(select()).toHaveTextContent("Product Backlog");
		expect(select()).toBeDisabled();
	});

	it("offers no page the project hides", async () => {
		renderSetting(true, {
			start_page: "backlog",
			pages: { hidden: ["timeline", "sprints"] },
		});
		const options = await openOptions();
		expect(options.map((option) => option.textContent)).toEqual([
			"Timeline (hidden)",
			"Open sprint, or the backlog when there is none (hidden)",
			"Product Backlog",
		]);
		expect(
			options.map((option) => option.getAttribute("aria-disabled") === "true"),
		).toEqual([true, true, false]);
		expect(
			screen.queryByText(/project opens on the first page/),
		).not.toBeInTheDocument();
	});

	it("says a project that never chose opens elsewhere once Timeline is hidden", () => {
		renderSetting(true, { pages: { hidden: ["timeline"] } });
		expect(select()).toHaveTextContent("Timeline (hidden)");
		expect(
			screen.getByText(/project opens on the first page/),
		).toBeInTheDocument();
	});

	it("keeps a start page hidden since and says the project opens elsewhere", () => {
		renderSetting(true, {
			start_page: "backlog",
			pages: { hidden: ["backlog"] },
		});
		expect(select()).toHaveTextContent("Product Backlog");
		expect(
			screen.getByText(
				"This page is hidden, so the project opens on the first page that is shown.",
			),
		).toBeInTheDocument();
	});
});
