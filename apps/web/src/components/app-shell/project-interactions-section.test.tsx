import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	cleanup,
	fireEvent,
	render,
	screen,
	within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const get = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get } } }));

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Link: ({
		to,
		children,
		...rest
	}: {
		to: string;
		children?: React.ReactNode;
	}) => (
		<a href={to} {...rest}>
			{children}
		</a>
	),
	useRouterState: ({
		select,
	}: {
		select: (state: { location: { pathname: string } }) => unknown;
	}) => select({ location: { pathname: "/projects/p1/interactions/backlog" } }),
}));
// The actions the user holds in the project; null for all of them.
const projectActions = vi.hoisted(() => ({ granted: null as string[] | null }));
vi.mock("@/hooks/use-permissions", () => ({
	usePermissions: () => ({ hasPermission: () => false }),
}));
vi.mock("@/hooks/use-project-permissions", () => ({
	useProjectPermissions: () => ({
		hasProjectPermission: (action: string) =>
			projectActions.granted === null ||
			projectActions.granted.includes(action),
	}),
}));

import { registerBulkTaskActions } from "@/components/projects/interactions/bulk-task-actions";
import { SidebarProvider } from "@/components/ui/sidebar";
import type { Task } from "@/lib/interaction-api";
import { useTaskSelectionStore } from "@/lib/task-selection-store";
import { ProjectInteractionsSection } from "./app-sidebar";

const PINS_KEY = "paca:sidebar-interaction-pins:p1";

const sprint = (id: string, name: string, status: string) => ({
	id,
	project_id: "p1",
	name,
	status,
	created_at: "2026-01-01T00:00:00Z",
	updated_at: "2026-01-01T00:00:00Z",
});
const sprints = [
	sprint("a1", "Sprint 7", "active"),
	sprint("d1", "Sprint 8", "planned"),
	sprint("d2", "Sprint 9", "planned"),
	sprint("c1", "Sprint 6", "completed"),
];

/**
 * Serves the project (with these settings), its sprint lists and its sprints.
 * `ownRead` is how the read of a single sprint goes.
 */
function serve(
	settings: Record<string, unknown> = {},
	ownRead: "answers" | "hangs" | "fails" = "answers",
) {
	get.mockImplementation(
		(url: string, config?: { params?: { status?: string } }) => {
			if (url === "/projects/p1") {
				return Promise.resolve({ data: { data: { id: "p1", settings } } });
			}
			if (url === "/projects/p1/sprints") {
				const items = sprints.filter(
					(s) => s.status === config?.params?.status,
				);
				return Promise.resolve({
					data: { data: { items, total_count: items.length } },
				});
			}
			if (ownRead === "hangs") return new Promise(() => {});
			if (ownRead === "fails") return Promise.reject(new Error("unavailable"));
			const one = sprints.find((s) => url === `/projects/p1/sprints/${s.id}`);
			return one
				? Promise.resolve({ data: { data: one } })
				: Promise.reject(new Error("not found"));
		},
	);
}

function renderSection() {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<SidebarProvider>
				<ProjectInteractionsSection projectId="p1" />
			</SidebarProvider>
		</QueryClientProvider>,
	);
}

/** The menu's entries, top to bottom, once the draft sprints have loaded. */
async function entries() {
	await screen.findByRole("link", { name: "Sprint 9" });
	return screen.getAllByRole("link").map((link) => link.textContent);
}

beforeEach(() => {
	vi.resetAllMocks();
	localStorage.clear();
	projectActions.granted = null;
});
afterEach(cleanup);

describe("ProjectInteractionsSection", () => {
	it("lists its sections in the default order", async () => {
		serve();
		renderSection();
		// Completed sprints start collapsed.
		expect(await entries()).toEqual([
			"Timeline",
			"Product Backlog",
			"Sprint 7",
			"Sprint 8",
			"Sprint 9",
		]);
		expect(screen.queryByText("Pinned")).not.toBeInTheDocument();
	});

	it("follows the order the project sets", async () => {
		serve({
			interactions_menu: {
				order: ["planned_sprints", "open_sprints", "backlog"],
			},
		});
		renderSection();
		await screen.findByRole("link", { name: "Sprint 7" });
		await vi.waitFor(async () =>
			expect(await entries()).toEqual([
				"Sprint 8",
				"Sprint 9",
				"Sprint 7",
				"Product Backlog",
				"Timeline",
			]),
		);
	});

	it("pins an entry to the top and remembers it", async () => {
		serve();
		renderSection();
		await entries();

		await userEvent
			.setup()
			.click(screen.getByRole("button", { name: "Pin Product Backlog" }));

		expect(screen.getByText("Pinned")).toBeInTheDocument();
		expect(await entries()).toEqual([
			"Product Backlog",
			"Timeline",
			"Sprint 7",
			"Sprint 8",
			"Sprint 9",
		]);
		expect(localStorage.getItem(PINS_KEY)).toBe('["backlog"]');
	});

	it("shows a pinned sprint among the pins only and counts it out of its group", async () => {
		localStorage.setItem(PINS_KEY, '["sprint:d2"]');
		serve();
		renderSection();

		expect(await entries()).toEqual([
			"Sprint 9",
			"Timeline",
			"Product Backlog",
			"Sprint 7",
			"Sprint 8",
		]);
		const drafts = screen.getByRole("button", { name: /Draft Sprints/ });
		expect(within(drafts).getByText("1")).toBeInTheDocument();
	});

	it.each([
		"hangs",
		"fails",
	] as const)("keeps a listed sprint among the pins when its own read %s", async (ownRead) => {
		localStorage.setItem(PINS_KEY, '["sprint:d2"]');
		serve({}, ownRead);
		renderSection();

		await screen.findByRole("link", { name: "Sprint 8" });
		expect(await entries()).toEqual([
			"Sprint 9",
			"Timeline",
			"Product Backlog",
			"Sprint 7",
			"Sprint 8",
		]);
		// Its button unpins it; a "Pin" button there would do the opposite of
		// what it says.
		expect(
			screen.getByRole("button", { name: "Options for Sprint 9" }),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Pin Sprint 9" }),
		).not.toBeInTheDocument();
	});

	it("moves a pin up from its menu and unpins it", async () => {
		localStorage.setItem(PINS_KEY, '["timeline","backlog"]');
		serve();
		renderSection();
		const user = userEvent.setup();
		await entries();

		await user.click(
			screen.getByRole("button", { name: "Options for Product Backlog" }),
		);
		await user.click(await screen.findByRole("menuitem", { name: "Move up" }));
		expect((await entries()).slice(0, 2)).toEqual([
			"Product Backlog",
			"Timeline",
		]);

		await user.click(
			screen.getByRole("button", { name: "Options for Product Backlog" }),
		);
		await user.click(await screen.findByRole("menuitem", { name: "Unpin" }));
		expect(await entries()).toEqual([
			"Timeline",
			"Product Backlog",
			"Sprint 7",
			"Sprint 8",
			"Sprint 9",
		]);
		expect(localStorage.getItem(PINS_KEY)).toBe('["timeline"]');
	});

	it("leaves out a pin whose sprint is gone", async () => {
		localStorage.setItem(PINS_KEY, '["sprint:gone"]');
		serve();
		renderSection();

		expect(await entries()).toEqual([
			"Timeline",
			"Product Backlog",
			"Sprint 7",
			"Sprint 8",
			"Sprint 9",
		]);
		expect(screen.queryByText("Pinned")).not.toBeInTheDocument();
	});

	it.each([
		["Sprint 7", "a1"],
		["Product Backlog", null],
	])("moves every selected task when one is dropped on %s", async (name, sprintId) => {
		serve();
		renderSection();
		await entries();
		const selected = ["t1", "t2"].map((id) => ({ id }) as Task);
		useTaskSelectionStore.getState().add(selected);
		const update = vi.fn(async () => {});
		const unregister = registerBulkTaskActions({
			projectId: "p1",
			taskIdPrefix: "PRJ",
			canEdit: true,
			canDelete: true,
			update,
			requestDelete: vi.fn(),
		});

		fireEvent.drop(screen.getByRole("link", { name }), {
			dataTransfer: { getData: () => "t2" },
		});

		expect(update).toHaveBeenCalledWith(selected, { sprint_id: sprintId });
		unregister();
		useTaskSelectionStore.getState().clear();
	});

	describe("with only some of the pages open to the user", () => {
		const sprintReads = () =>
			get.mock.calls.filter(([url]) =>
				(url as string).startsWith("/projects/p1/sprints"),
			);

		it("lists only the Timeline and the backlog without sprints:read", async () => {
			projectActions.granted = ["tasks:read", "tasks:write", "views:read"];
			localStorage.setItem(PINS_KEY, '["sprint:d2"]');
			serve();
			renderSection();

			await screen.findByRole("link", { name: "Product Backlog" });
			expect(
				screen.getAllByRole("link").map((link) => link.textContent),
			).toEqual(["Timeline", "Product Backlog"]);
			expect(
				screen.queryByRole("button", { name: /Draft Sprints/ }),
			).not.toBeInTheDocument();
			expect(screen.queryByText("Pinned")).not.toBeInTheDocument();
			expect(sprintReads()).toEqual([]);
		});

		it("leaves the sprints out without views:read, as their pages list views", async () => {
			projectActions.granted = ["tasks:read", "sprints:read"];
			localStorage.setItem(PINS_KEY, '["sprint:d2"]');
			serve();
			renderSection();

			// The project is read for the pages it hides; nothing else is.
			await vi.waitFor(() => expect(get).toHaveBeenCalledWith("/projects/p1"));
			expect(screen.queryByText("Interactions")).not.toBeInTheDocument();
			expect(screen.queryAllByRole("link")).toEqual([]);
			expect(get.mock.calls.map(([url]) => url)).toEqual(["/projects/p1"]);
		});

		it("keeps the project's order among the entries it shows", async () => {
			projectActions.granted = ["tasks:read", "views:read"];
			serve({ interactions_menu: { order: ["backlog", "timeline"] } });
			renderSection();

			await vi.waitFor(() =>
				expect(
					screen.getAllByRole("link").map((link) => link.textContent),
				).toEqual(["Product Backlog", "Timeline"]),
			);
		});

		it("leaves the section out when none of its pages is open", () => {
			projectActions.granted = ["tasks:read", "tasks:write"];
			serve();
			renderSection();

			expect(screen.queryByText("Interactions")).not.toBeInTheDocument();
			expect(screen.queryAllByRole("link")).toEqual([]);
			expect(sprintReads()).toEqual([]);
		});
	});

	describe("with pages the project hides", () => {
		it("leaves out hidden entries, their pins and their sections", async () => {
			localStorage.setItem(PINS_KEY, '["timeline","sprint:d2"]');
			serve({ pages: { hidden: ["timeline", "sprints"] } });
			renderSection();

			await vi.waitFor(() =>
				expect(
					screen.getAllByRole("link").map((link) => link.textContent),
				).toEqual(["Product Backlog"]),
			);
			expect(screen.queryByText("Pinned")).not.toBeInTheDocument();
			expect(
				screen.queryByRole("button", { name: /Draft Sprints/ }),
			).not.toBeInTheDocument();
		});

		it("leaves the section out when every page is hidden, admins included", async () => {
			serve({ pages: { hidden: ["timeline", "backlog", "sprints"] } });
			renderSection();

			await vi.waitFor(() => expect(get).toHaveBeenCalledWith("/projects/p1"));
			await vi.waitFor(() =>
				expect(screen.queryByText("Interactions")).not.toBeInTheDocument(),
			);
			expect(screen.queryAllByRole("link")).toEqual([]);
		});
	});
});
