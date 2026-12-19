import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/project-api", async (original) => ({
	...(await original<typeof import("@/lib/project-api")>()),
	customFieldsQueryOptions: () => ({
		queryKey: ["custom-fields"],
		queryFn: async () => [],
	}),
	taskStatusesQueryOptions: () => ({
		queryKey: ["statuses"],
		queryFn: async () => [],
	}),
	taskTypesQueryOptions: () => ({
		queryKey: ["task-types"],
		queryFn: async () => [],
	}),
}));

import type { InteractionView, ViewConfig } from "@/lib/interaction-api";
import { ViewSettingsPanel } from "./view-settings-panel";

const bySprint: ViewConfig = {
	column_by: "sprint",
	quick_filters: ["assignee", "sprint", "status"],
};

const view: InteractionView = {
	id: "v1",
	name: "Board",
	view_type: "board",
	layout: "Board",
	config: bySprint,
	position: 0,
	is_personalized: false,
	shared_config: bySprint,
};

const sprintFilter: ViewConfig = {
	...bySprint,
	filters: { sprints: { all: false, items: { s1: true } } },
};

function renderPanel(canReadSprints: boolean, config: ViewConfig = bySprint) {
	const onSave = vi.fn(async () => {});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<ViewSettingsPanel
				projectId="p1"
				view={{ ...view, config, shared_config: config }}
				open
				onOpenChange={() => {}}
				onSave={onSave}
				onPreview={() => {}}
				onSaveForEveryone={async () => {}}
				canReadSprints={canReadSprints}
			/>
		</QueryClientProvider>,
	);
	return { onSave };
}

/** The value shown by the "Column by" setting. */
const columnBy = () =>
	within(screen.getByText("Column by").parentElement as HTMLElement).getByRole(
		"combobox",
	);

/** The settings on the open tab. */
const openTab = () => within(screen.getByRole("tabpanel"));

afterEach(cleanup);

describe("ViewSettingsPanel without sprints:read", () => {
	it("offers neither sprint grouping nor the sprint quick filter", async () => {
		const user = userEvent.setup();
		renderPanel(false);

		// Saved grouped by sprint, the view is shown grouped by status.
		expect(columnBy()).toHaveTextContent("Status");
		await user.click(columnBy());
		expect(
			await screen.findByRole("option", { name: "Status" }),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("option", { name: "Sprint" }),
		).not.toBeInTheDocument();
		await user.keyboard("{Escape}");

		await user.click(screen.getByRole("tab", { name: "Quick filters" }));
		expect(
			openTab().getByRole("checkbox", { name: "Status" }),
		).toBeInTheDocument();
		expect(
			openTab().queryByRole("checkbox", { name: "Sprint" }),
		).not.toBeInTheDocument();
	});

	it("keeps the saved grouping and sprint quick filter on save", async () => {
		const user = userEvent.setup();
		const { onSave } = renderPanel(false);

		await user.click(screen.getByRole("tab", { name: "Quick filters" }));
		await user.click(openTab().getByRole("checkbox", { name: "Status" }));
		await user.click(screen.getByRole("button", { name: "Save" }));

		expect(onSave).toHaveBeenCalledWith("v1", {
			column_by: "sprint",
			quick_filters: ["assignee", "sprint"],
		});
	});

	it("hides the sprint filter and keeps a saved one on save", async () => {
		const user = userEvent.setup();
		const { onSave } = renderPanel(false, sprintFilter);

		// The hidden filter is not counted on the tab either.
		await user.click(screen.getByRole("tab", { name: "Filters" }));
		expect(
			openTab().getByRole("button", { name: /Statuses/ }),
		).toBeInTheDocument();
		expect(
			openTab().queryByRole("button", { name: /Sprints/ }),
		).not.toBeInTheDocument();

		await user.click(screen.getByRole("tab", { name: "Quick filters" }));
		await user.click(openTab().getByRole("checkbox", { name: "Status" }));
		await user.click(screen.getByRole("button", { name: "Save" }));

		expect(onSave).toHaveBeenCalledWith("v1", {
			...sprintFilter,
			quick_filters: ["assignee", "sprint"],
		});
	});
});

describe("ViewSettingsPanel with sprints:read", () => {
	it("offers the sprint filter", async () => {
		const user = userEvent.setup();
		renderPanel(true, sprintFilter);

		await user.click(screen.getByRole("tab", { name: /^Filters/ }));
		expect(
			openTab().getByRole("button", { name: /Sprints/ }),
		).toBeInTheDocument();
	});

	it("offers sprint grouping and the sprint quick filter", async () => {
		const user = userEvent.setup();
		renderPanel(true);

		expect(columnBy()).toHaveTextContent("Sprint");
		await user.click(screen.getByRole("tab", { name: "Quick filters" }));
		expect(
			openTab().getByRole("checkbox", { name: "Sprint" }),
		).toBeInTheDocument();
	});
});
