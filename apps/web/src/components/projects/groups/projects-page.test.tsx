// The Projects page against a small stand-in for the API.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	createFileRoute: () => (options: unknown) => options,
	Link: ({
		to,
		params,
		children,
		...rest
	}: {
		to: string;
		params?: Record<string, string>;
		children?: ReactNode;
	}) => (
		<a
			href={to.replace(/\$(\w+)/g, (_, name) => params?.[name] ?? "")}
			{...rest}
		>
			{children}
		</a>
	),
}));
const { http, showErrorToast } = vi.hoisted(() => ({
	http: {
		get: vi.fn(),
		post: vi.fn(),
		put: vi.fn(),
		patch: vi.fn(),
		delete: vi.fn(),
	},
	showErrorToast: vi.fn(),
}));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));
vi.mock("@/lib/notify", () => ({ showErrorToast }));

import {
	projectQueryOptions,
	projectsByGroupInfiniteQueryOptions,
} from "@/lib/project-api";
import { ProjectsPage } from "./projects-page";

const ALL_ON_GROUP = [
	"project_groups:read",
	"project_groups:write",
	"projects:create",
];
const group = (id: string, name: string, count: number, actions: string[]) => ({
	id,
	name,
	project_count: count,
	actions,
});
const project = (id: string, name: string, groupId: string | null = null) => ({
	id,
	name,
	description: "",
	task_id_prefix: id.toUpperCase(),
	project_group_id: groupId,
	settings: {},
	created_at: "2026-01-01T00:00:00Z",
});
type Project = ReturnType<typeof project> & { open_task_count?: number };

/** What the stand-in answers; an Error fails the request. */
let api: {
	projects: Project[] | Error;
	pageSize: number;
	groups: ReturnType<typeof group>[] | Error;
	starred: Project[] | Error;
	/** The caller's actions, workspace-wide and in every project. */
	actions: string[];
	projectActions: string[];
};

const refusal = (status: number, code: string) =>
	Object.assign(new Error(code), {
		isAxiosError: true,
		response: { status, data: { error_code: code } },
	});

function answer(url: string, page = 1): unknown {
	if (url === "/projects") {
		if (api.projects instanceof Error) return api.projects;
		return {
			items: api.projects.slice((page - 1) * api.pageSize, page * api.pageSize),
			total: api.projects.length,
			page,
			page_size: api.pageSize,
		};
	}
	if (url === "/project-groups") {
		return api.groups instanceof Error ? api.groups : { items: api.groups };
	}
	if (url === "/users/me/project-shortlist") {
		return api.starred instanceof Error
			? api.starred
			: { starred: api.starred, recent: [] };
	}
	if (url === "/users/me/global-permissions") return { actions: api.actions };
	if (url.endsWith("/members/me/permissions")) {
		return { actions: api.projectActions };
	}
	throw new Error(`unexpected request: ${url}`);
}

beforeEach(() => {
	vi.clearAllMocks();
	api = {
		projects: [],
		pageSize: 50,
		groups: [],
		starred: [],
		actions: [],
		projectActions: [],
	};
	http.get.mockImplementation(
		async (url: string, config?: { params?: { page?: number } }) => {
			const data = answer(url, config?.params?.page);
			if (data instanceof Error) throw data;
			return { data: { data } };
		},
	);
	for (const send of [http.post, http.put, http.patch, http.delete]) {
		send.mockResolvedValue({ data: { data: {} } });
	}
});

/** Whether project "a", opened before, is fetched again on the next visit. */
let staleProject: () => boolean | undefined;
/** Fetches everything again, as when the user comes back to the window. */
let refresh: () => void;

function renderPage({ visitedWhenEmpty = false } = {}) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	// Left behind by a visit to the project.
	client.setQueryData(projectQueryOptions("a").queryKey, {} as never);
	staleProject = () =>
		client.getQueryState(projectQueryOptions("a").queryKey)?.isInvalidated;
	refresh = () => void client.invalidateQueries();
	if (visitedWhenEmpty) {
		client.setQueryData(projectsByGroupInfiniteQueryOptions().queryKey, {
			pages: [{ items: [], total: 0, page: 1, page_size: 50 }],
			pageParams: [1],
		});
	}
	render(
		<QueryClientProvider client={client}>
			<ProjectsPage />
		</QueryClientProvider>,
	);
	return userEvent.setup();
}

/** Every section as "name (count): cards", top to bottom. */
const sections = () =>
	screen.queryAllByRole("region").map((section) => {
		const cards = within(section)
			.queryAllByRole("link")
			.map((link) => link.textContent);
		const count = section.querySelector("h3 + span")?.textContent;
		return `${section.getAttribute("aria-label")} (${count}): ${cards.join(", ")}`;
	});
const button = (name: string | RegExp) => screen.findByRole("button", { name });
const menuItem = (name: string) => screen.findByRole("menuitem", { name });
const menuItems = () =>
	screen.getAllByRole("menuitem").map((item) => item.textContent);

describe("sections", () => {
	it("draws a group once its first card is loaded, and empty ones after the last page", async () => {
		api.pageSize = 2;
		api.groups = [
			group("g0", "Aardvark Media", 0, ALL_ON_GROUP),
			group("g1", "Acme Logistics", 3, []),
			group("g2", "Globex Health", 1, []),
		];
		api.projects = [
			project("a", "Customer portal", "g1"),
			project("b", "Driver app", "g1"),
			project("c", "Warehouse", "g1"),
			project("d", "Telemedicine", "g2"),
			project("e", "Booth demo"),
			project("f", "Prototype"),
		];
		const user = renderPage();

		await waitFor(() =>
			expect(sections()).toEqual([
				"Acme Logistics (3): Customer portal, Driver app",
			]),
		);

		await user.click(await button("Load more"));
		await waitFor(() =>
			expect(sections()).toEqual([
				"Acme Logistics (3): Customer portal, Driver app, Warehouse",
				"Globex Health (1): Telemedicine",
			]),
		);

		await user.click(await button("Load more"));
		await waitFor(() =>
			expect(sections()).toEqual([
				"Aardvark Media (0): ",
				"Acme Logistics (3): Customer portal, Driver app, Warehouse",
				"Globex Health (1): Telemedicine",
				"No group (2): Booth demo, Prototype",
			]),
		);
		expect(
			screen.queryByRole("button", { name: "Load more" }),
		).not.toBeInTheDocument();
	});

	it("shows a project once when a new one moves it to the next page", async () => {
		api.pageSize = 2;
		api.groups = [group("g1", "Acme Logistics", 3, [])];
		api.projects = ["Billing", "Customer portal", "Driver app"].map((name) =>
			project(name, name, "g1"),
		);
		const user = renderPage();
		const loadMore = await button("Load more");
		api.projects.unshift(project("a", "Analytics", "g1"));

		await user.click(loadMore);
		await waitFor(() =>
			expect(sections()).toEqual([
				"Acme Logistics (3): Billing, Customer portal, Driver app",
			]),
		);
	});

	it("puts the starred projects on top, with their group, also when their page is not loaded", async () => {
		api.pageSize = 1;
		api.groups = [group("g1", "Acme Logistics", 2, [])];
		const portal = project("a", "Customer portal", "g1");
		const driver = project("b", "Driver app", "g1");
		api.projects = [portal, driver];
		api.starred = [driver];
		renderPage();

		await waitFor(() =>
			expect(sections()).toEqual([
				"Starred (1): Driver app",
				"Acme Logistics (2): Customer portal",
			]),
		);
		expect(screen.getByRole("region", { name: "Starred" })).toHaveTextContent(
			"B · Acme Logistics",
		);
	});

	it("is one plain list where there are no groups", async () => {
		api.projects = [project("a", "Bakery website"), project("b", "Portfolio")];
		renderPage();
		await waitFor(() =>
			expect(sections()).toEqual([
				"All projects (2): Bakery website, Portfolio",
			]),
		);
	});

	it("counts every project without a group, also those not loaded yet", async () => {
		api.pageSize = 2;
		api.groups = [group("g1", "Acme Logistics", 1, [])];
		api.projects = [
			project("a", "Customer portal", "g1"),
			project("b", "Booth demo"),
			project("c", "Prototype"),
			project("d", "Website"),
		];
		renderPage();
		await waitFor(() =>
			expect(sections()).toEqual([
				"Acme Logistics (1): Customer portal",
				"No group (3): Booth demo",
			]),
		);
	});

	it("counts no fewer than it shows when projects are deleted before the next page", async () => {
		api.pageSize = 3;
		api.groups = [group("g1", "Acme Logistics", 2, [])];
		const website = project("c", "Website");
		api.projects = [
			project("a", "Customer portal", "g1"),
			project("b", "Driver app", "g1"),
			website,
			project("d", "Prototype"),
		];
		const user = renderPage();
		const loadMore = await button("Load more");
		expect(sections()).toContain("No group (2): Website");
		api.projects = [website];

		await user.click(loadMore);
		await waitFor(() => expect(loadMore).not.toBeInTheDocument());
		expect(sections()).toContain("No group (1): Website");
	});

	it("folds a section", async () => {
		api.projects = [project("a", "Bakery website")];
		const user = renderPage();
		const heading = await button("All projects");
		await user.click(heading);
		expect(heading).toHaveAttribute("aria-expanded", "false");
		expect(screen.queryByRole("link")).not.toBeInTheDocument();
	});
});

it("shows the open task count only when the API sends one", async () => {
	api.projects = [
		{ ...project("a", "One"), open_task_count: 1 },
		{ ...project("b", "None"), open_task_count: 0 },
		project("c", "Unknown"),
	];
	renderPage();
	await screen.findByRole("link", { name: "One" });
	const cards = screen.getAllByRole("listitem");
	expect(cards[0]).toHaveTextContent("1 open task");
	expect(cards[1]).toHaveTextContent("0 open tasks");
	expect(cards[2]).not.toHaveTextContent("open task");
	for (const url of ["/projects", "/users/me/project-shortlist"]) {
		expect(http.get).toHaveBeenCalledWith(url, {
			params: expect.objectContaining({ include: "open_task_count" }),
		});
	}
});

describe("states", () => {
	it.each([
		[
			"is empty to someone who sees every project",
			["projects:read"],
			/^No projects in this group yet/,
		],
		[
			"shows them no project to anyone else",
			[],
			/^There is no project in this group that you can open/,
		],
	])("says that a group %s", async (_name, actions, text) => {
		api.actions = actions;
		api.groups = [group("g1", "Acme Logistics", 0, ALL_ON_GROUP)];
		renderPage();
		expect(await screen.findByText(text)).toBeInTheDocument();
	});

	it.each([
		[["projects:create"], "Create your first project to get started."],
		[[], "Projects appear here once someone adds you to them."],
	])("explains an empty page to someone with %j", async (actions, hint) => {
		api.actions = actions;
		renderPage();
		expect(await screen.findByText(hint)).toBeInTheDocument();
	});

	describe("while the projects are fetched again", () => {
		const GROUP_CLAIM = /^There is no project in this group/;
		const PAGE_CLAIM = "No projects yet";

		/** Holds the answers for the project list until the returned call. */
		function holdProjects() {
			const respond = http.get.getMockImplementation();
			let release = () => {};
			const held = new Promise<void>((resolve) => {
				release = resolve;
			});
			http.get.mockImplementation(async (url: string, config?: unknown) => {
				if (url === "/projects") await held;
				return respond?.(url, config);
			});
			return () => release();
		}

		it("does not call a group empty on the next visit", async () => {
			api.groups = [group("g1", "Acme Logistics", 1, [])];
			api.projects = [project("a", "Customer portal", "g1")];
			const release = holdProjects();
			renderPage({ visitedWhenEmpty: true });
			await screen.findByRole("region", { name: "Acme Logistics" });
			expect(screen.queryByText(GROUP_CLAIM)).not.toBeInTheDocument();
			release();
			expect(
				await screen.findByRole("link", { name: "Customer portal" }),
			).toBeInTheDocument();
		});

		it("does not call the page empty on the next visit", async () => {
			const release = holdProjects();
			renderPage({ visitedWhenEmpty: true });
			// Long enough for the groups to arrive.
			await new Promise((resolve) => setTimeout(resolve, 20));
			expect(screen.queryByText(PAGE_CLAIM)).not.toBeInTheDocument();
			release();
			expect(await screen.findByText(PAGE_CLAIM)).toBeInTheDocument();
		});

		it("does not call a group empty that got its first project", async () => {
			api.groups = [group("g1", "Acme Logistics", 0, [])];
			renderPage();
			await screen.findByText(GROUP_CLAIM);
			const release = holdProjects();
			api.groups = [group("g1", "Acme Logistics", 1, [])];
			api.projects = [project("a", "Customer portal", "g1")];
			refresh();
			await waitFor(() => expect(sections()).toEqual(["Acme Logistics (1): "]));
			expect(screen.queryByText(GROUP_CLAIM)).not.toBeInTheDocument();
			release();
			expect(
				await screen.findByRole("link", { name: "Customer portal" }),
			).toBeInTheDocument();
		});

		it.each([
			["group", [group("g1", "Acme Logistics", 0, [])], GROUP_CLAIM],
			["page", [], PAGE_CLAIM],
		])("keeps saying that an empty %s is empty", async (_what, groups, text) => {
			api.groups = groups;
			renderPage();
			const claim = await screen.findByText(text);
			const release = holdProjects();
			http.get.mockClear();
			refresh();
			await waitFor(() =>
				expect(http.get).toHaveBeenCalledWith("/projects", expect.anything()),
			);
			// The groups are fresh by now, the projects are not.
			await new Promise((resolve) => setTimeout(resolve, 20));
			expect(claim).toBeInTheDocument();
			release();
		});
	});

	it("offers a retry when the groups cannot be loaded", async () => {
		api.projects = [project("a", "Bakery website")];
		api.groups = refusal(500, "INTERNAL_ERROR");
		const user = renderPage();
		expect(
			await screen.findByText("Could not load the projects."),
		).toBeInTheDocument();
		api.groups = [];
		await user.click(await button("Retry"));
		expect(
			await screen.findByRole("link", { name: "Bakery website" }),
		).toBeInTheDocument();
	});

	it("works without stars when the shortlist cannot be loaded", async () => {
		api.projects = [project("a", "Bakery website")];
		api.starred = refusal(500, "INTERNAL_ERROR");
		renderPage();
		await screen.findByRole("link", { name: "Bakery website" });
		expect(
			screen.queryByRole("button", { name: /^Star/ }),
		).not.toBeInTheDocument();
	});
});

describe("starring", () => {
	it("is a toggle button that keeps its name", async () => {
		const portal = project("a", "Customer portal");
		api.projects = [portal];
		const user = renderPage();
		const star = await button("Star Customer portal");
		expect(star).toHaveAttribute("aria-pressed", "false");

		api.starred = [portal];
		await user.click(star);
		expect(http.put).toHaveBeenCalledWith("/projects/a/star", {
			starred: true,
		});
		await waitFor(() => expect(sections()).toHaveLength(2));
		expect(star).toHaveAttribute("aria-pressed", "true");

		await user.click(star);
		expect(http.put).toHaveBeenLastCalledWith("/projects/a/star", {
			starred: false,
		});
	});

	it("sends quick clicks one after the other", async () => {
		api.projects = [project("a", "Customer portal")];
		let answered = () => {};
		http.put.mockReturnValueOnce(
			new Promise((resolve) => {
				answered = () => resolve({ data: {} });
			}),
		);
		const sent = () => http.put.mock.calls.map(([, body]) => body.starred);
		const user = renderPage();
		const star = await button("Star Customer portal");
		await user.click(star);
		await user.click(star);
		expect(sent()).toEqual([true]);
		answered();
		await waitFor(() => expect(sent()).toEqual([true, false]));
	});

	it("goes back when the request fails", async () => {
		api.projects = [project("a", "Customer portal")];
		let fail = () => {};
		http.put.mockReturnValue(
			new Promise((_resolve, reject) => {
				fail = () => reject(refusal(500, "INTERNAL_ERROR"));
			}),
		);
		const user = renderPage();
		const star = await button("Star Customer portal");
		await user.click(star);
		expect(star).toHaveAttribute("aria-pressed", "true");
		fail();
		await waitFor(() => expect(star).toHaveAttribute("aria-pressed", "false"));
	});
});

describe("what one may do", () => {
	it("offers a reader nothing but the projects", async () => {
		api.groups = [group("g1", "Acme Logistics", 1, [])];
		api.projects = [project("b", "Booth demo")];
		renderPage();
		await screen.findByRole("link", { name: "Booth demo" });
		for (const name of ["New group", "New project", /^Actions for/, /^More/]) {
			expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
		}
	});

	it("gives the lead of one group its menu, and projects but no groups to create", async () => {
		api.groups = [
			group("g1", "Acme Logistics", 1, ALL_ON_GROUP),
			group("g2", "Globex Health", 1, ["project_groups:read"]),
		];
		api.projects = [
			project("a", "Customer portal", "g1"),
			project("b", "Telemedicine", "g2"),
		];
		const user = renderPage();
		expect(await button("New project")).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "New group" }),
		).not.toBeInTheDocument();
		await user.click(await button("Actions for group Acme Logistics"));
		await menuItem("Members");
		expect(menuItems()).toEqual(["Members", "Rename", "Delete"]);
	});

	it("leads someone who may only read a group to its members", async () => {
		api.groups = [group("g2", "Globex Health", 1, ["project_groups:read"])];
		const user = renderPage();
		await user.click(await button("Actions for group Globex Health"));
		expect(await menuItem("Members")).toHaveAttribute(
			"href",
			"/project-groups/g2",
		);
		expect(menuItems()).toEqual(["Members"]);
	});

	it.each([
		["projects:write"],
		["roles:assign"],
	])("says that %s alone is not enough to move a project", async (action) => {
		api.groups = [group("g1", "Acme Logistics", 0, ALL_ON_GROUP)];
		api.projects = [project("a", "Booth demo")];
		api.projectActions = [action];
		const user = renderPage();
		await user.click(await button("More actions for Booth demo"));
		expect(
			await screen.findByText(/^You can't move this project/),
		).toBeInTheDocument();
		expect(screen.queryByText("Move to group")).not.toBeInTheDocument();
	});
});

describe("moving a project", () => {
	beforeEach(() => {
		api.groups = [
			group("g1", "Acme Logistics", 1, ["projects:create"]),
			group("g2", "Globex Health", 0, []),
			group("g3", "Internal", 0, ["projects:create"]),
		];
		api.projects = [project("a", "Customer portal", "g1")];
		api.projectActions = ["projects:write", "roles:assign"];
	});

	async function openGroups() {
		const user = renderPage();
		await user.click(await button("More actions for Customer portal"));
		const move = await menuItem("Move to group");
		await waitFor(() => expect(move).not.toHaveAttribute("aria-disabled"));
		// By keyboard: without a layout, jsdom cannot follow the pointer from the
		// menu into its submenu.
		move.focus();
		await user.keyboard("{ArrowRight}");
		await screen.findByRole("menuitemradio", { name: "No group" });
		return async (name: string) => {
			screen.getByRole("menuitemradio", { name }).focus();
			await user.keyboard("{Enter}");
			return user;
		};
	}

	it("asks for the rights on the project only when the menu opens", async () => {
		const asked = () =>
			http.get.mock.calls.some(([url]) => url.includes("/projects/a/"));
		const user = renderPage();
		const menu = await button("More actions for Customer portal");
		expect(asked()).toBe(false);
		await user.click(menu);
		await waitFor(() => expect(asked()).toBe(true));
	});

	it("offers the groups one may create in, with the current one checked", async () => {
		await openGroups();
		const options = screen.getAllByRole("menuitemradio");
		expect(options.map((el) => el.textContent)).toEqual([
			"Acme Logistics",
			"Internal",
			"No group",
		]);
		expect(options[0]).toBeChecked();
	});

	const GAIN =
		"The members of the new group get access to this project, with the roles they have in the group.";
	const LOSE =
		"The members of the current group lose the access they have through that group.";
	const DIRECT = "Roles given directly in this project stay as they are.";

	it.each([
		{
			from: "g1",
			to: "Internal",
			title: 'Move "Customer portal" to "Internal"?',
			text: [GAIN, LOSE, DIRECT],
			submit: "Move project",
			id: "g3",
		},
		{
			from: null,
			to: "Internal",
			title: 'Move "Customer portal" to "Internal"?',
			text: [GAIN, DIRECT],
			submit: "Move project",
			id: "g3",
		},
		{
			from: "g1",
			to: "No group",
			title: 'Take "Customer portal" out of its group?',
			text: [LOSE, DIRECT],
			submit: "Take out of group",
			id: null,
		},
	])("from $from to $to, after saying who gets and who loses access", async ({
		from,
		to,
		title,
		text,
		submit,
		id,
	}) => {
		api.projects = [project("a", "Customer portal", from)];
		const pick = await openGroups();
		const user = await pick(to);
		const dialog = await screen.findByRole("alertdialog", { name: title });
		expect(dialog).toHaveAccessibleDescription(text.join(" "));
		expect(http.put).not.toHaveBeenCalled();
		await user.click(within(dialog).getByRole("button", { name: submit }));
		expect(http.put.mock.calls).toEqual([
			["/projects/a/group", { project_group_id: id }],
		]);
		await waitFor(() => expect(dialog).not.toBeInTheDocument());
		expect(staleProject()).toBe(true);
	});

	it("leaves it where it is when cancelled", async () => {
		const pick = await openGroups();
		const user = await pick("Internal");
		await user.click(await button("Cancel"));
		await waitFor(() =>
			expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(),
		);
		expect(http.put).not.toHaveBeenCalled();
	});

	it("moves it once, and stays open while it does", async () => {
		http.put.mockReturnValue(new Promise(() => {}));
		const pick = await openGroups();
		const user = await pick("Internal");
		const submit = await button("Move project");
		await user.click(submit);
		await user.click(submit);
		await user.keyboard("{Escape}");
		expect(http.put).toHaveBeenCalledTimes(1);
		expect(screen.getByRole("alertdialog")).toBeInTheDocument();
	});

	it("keeps saying what is lost while the lists show the project moved", async () => {
		// The starred card stays where it is while the lists are fetched again.
		api.starred = api.projects as Project[];
		const user = renderPage();
		await user.click(
			(
				await screen.findAllByRole("button", {
					name: "More actions for Customer portal",
				})
			)[0],
		);
		const move = await menuItem("Move to group");
		await waitFor(() => expect(move).not.toHaveAttribute("aria-disabled"));
		move.focus();
		await user.keyboard("{ArrowRight}");
		(await screen.findByRole("menuitemradio", { name: "No group" })).focus();
		await user.keyboard("{Enter}");
		const dialog = await screen.findByRole("alertdialog");

		// The starred list arrives, the other one does not yet.
		const moved = [project("a", "Customer portal")];
		http.put.mockImplementation(async () => {
			api.projects = moved;
			api.starred = moved;
			const get = http.get.getMockImplementation() as typeof http.get;
			http.get.mockImplementation((url: string, config: unknown) =>
				url === "/projects" ? new Promise(() => {}) : get(url, config),
			);
			return { data: { data: {} } };
		});
		await user.click(
			within(dialog).getByRole("button", { name: "Take out of group" }),
		);
		await waitFor(() =>
			expect(
				within(
					screen.getByRole("region", { name: "Starred", hidden: true }),
				).queryByText(/Acme Logistics/),
			).not.toBeInTheDocument(),
		);
		expect(dialog).toHaveAccessibleDescription(`${LOSE} ${DIRECT}`);
	});

	it("does nothing when the current group is picked", async () => {
		const pick = await openGroups();
		await pick("Acme Logistics");
		expect(http.put).not.toHaveBeenCalled();
	});

	it("says which right is missing when the API refuses", async () => {
		http.put.mockRejectedValue(refusal(403, "FORBIDDEN"));
		const pick = await openGroups();
		const user = await pick("Internal");
		await user.click(await button("Move project"));
		await waitFor(() =>
			expect(showErrorToast).toHaveBeenCalledWith(
				expect.objectContaining({
					title: "Could not move the project",
					description: expect.stringContaining("assign every role"),
				}),
			),
		);
	});
});

describe("managing groups", () => {
	beforeEach(() => {
		api.actions = ["*"];
		api.groups = [group("g1", "Acme Logistics", 0, ALL_ON_GROUP)];
	});

	it("creates one with a trimmed name", async () => {
		const user = renderPage();
		await user.click(await button("New group"));
		const submit = await button("Create group");
		expect(submit).toBeDisabled();
		api.groups = [
			group("g1", "Acme Logistics", 0, ALL_ON_GROUP),
			group("g2", "Internal", 0, ALL_ON_GROUP),
		];
		await user.type(screen.getByLabelText("Group name"), "  Internal {Enter}");
		expect(http.post).toHaveBeenCalledWith("/project-groups", {
			name: "Internal",
		});
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		expect(sections()).toEqual(["Acme Logistics (0): ", "Internal (0): "]);
	});

	it("stays open while saving, submits once, and keeps the name when refused", async () => {
		let refuse = () => {};
		http.post.mockReturnValue(
			new Promise((_resolve, reject) => {
				refuse = () => reject(refusal(400, "PROJECT_GROUP_NAME_INVALID"));
			}),
		);
		const user = renderPage();
		await user.click(await button("New group"));
		const name = await screen.findByLabelText("Group name");
		await user.type(name, "Internal{Enter}");
		await user.type(name, "!{Enter}{Escape}");
		expect(http.post).toHaveBeenCalledTimes(1);
		expect(screen.getByRole("dialog")).toBeInTheDocument();
		refuse();
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: "Create group" }),
			).toBeEnabled(),
		);
		expect(name).toHaveValue("Internal!");
		await user.keyboard("{Escape}");
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
	});

	it("renames one", async () => {
		const user = renderPage();
		await user.click(await button("Actions for group Acme Logistics"));
		await user.click(await menuItem("Rename"));
		const name = await screen.findByLabelText("Group name");
		expect(name).toHaveValue("Acme Logistics");
		await user.clear(name);
		api.groups = [group("g1", "Acme", 0, ALL_ON_GROUP)];
		await user.type(name, "Acme{Enter}");
		expect(http.patch).toHaveBeenCalledWith("/project-groups/g1", {
			name: "Acme",
		});
		await waitFor(() => expect(sections()).toEqual(["Acme (0): "]));
	});

	it("deletes one after asking, and says its projects are kept", async () => {
		const user = renderPage();
		await user.click(await button("Actions for group Acme Logistics"));
		await user.click(await menuItem("Delete"));
		const dialog = await screen.findByRole("alertdialog");
		expect(dialog).toHaveTextContent(
			"Its projects stay and only lose the group, including any you cannot see.",
		);
		expect(http.delete).not.toHaveBeenCalled();
		api.groups = [];
		await user.click(
			within(dialog).getByRole("button", { name: "Delete group" }),
		);
		expect(http.delete).toHaveBeenCalledWith("/project-groups/g1");
		await waitFor(() => expect(sections()).toEqual([]));
		expect(staleProject()).toBe(true);
	});

	it("drops one that someone else has deleted already", async () => {
		http.delete.mockRejectedValue(refusal(404, "PROJECT_GROUP_NOT_FOUND"));
		const user = renderPage();
		await user.click(await button("Actions for group Acme Logistics"));
		await user.click(await menuItem("Delete"));
		api.groups = [];
		await user.click(await button("Delete group"));
		await waitFor(() =>
			expect(screen.queryByText("Acme Logistics")).not.toBeInTheDocument(),
		);
	});

	it("stays open while deleting", async () => {
		http.delete.mockReturnValue(new Promise(() => {}));
		const user = renderPage();
		await user.click(await button("Actions for group Acme Logistics"));
		await user.click(await menuItem("Delete"));
		await user.click(await button("Delete group"));
		await user.keyboard("{Escape}");
		expect(screen.getByRole("alertdialog")).toBeInTheDocument();
	});
});

describe("keyboard focus", () => {
	const portal = project("a", "Customer portal", "g1");
	const driver = project("b", "Driver app", "g1");
	const title = () => screen.getByRole("heading", { level: 1 });
	beforeEach(() => {
		api.groups = [
			group("g1", "Acme Logistics", 2, ALL_ON_GROUP),
			group("g3", "Internal", 0, ALL_ON_GROUP),
		];
		api.projects = [portal, driver];
		api.projectActions = ["projects:write", "roles:assign"];
	});

	/** Removes the star of the only card in the Starred section. */
	async function unstar() {
		api.starred = [portal];
		const user = renderPage();
		const starred = await screen.findByRole("region", { name: "Starred" });
		within(starred)
			.getByRole("button", { name: "Star Customer portal" })
			.focus();
		api.starred = [];
		await user.keyboard("{Enter}");
	}

	it("goes to the page heading when a card leaves Starred", async () => {
		await unstar();
		await waitFor(() => expect(title()).toHaveFocus());
	});

	it("goes there when a project moves to another group", async () => {
		const user = renderPage();
		(await button("More actions for Customer portal")).focus();
		await user.keyboard("{Enter}");
		const move = await menuItem("Move to group");
		await waitFor(() => expect(move).not.toHaveAttribute("aria-disabled"));
		move.focus();
		await user.keyboard("{ArrowRight}");
		(await screen.findByRole("menuitemradio", { name: "Internal" })).focus();
		await user.keyboard("{Enter}");
		(await button("Move project")).focus();
		api.projects = [driver, { ...portal, project_group_id: "g3" }];
		await user.keyboard("{Enter}");
		await waitFor(() => expect(title()).toHaveFocus());
	});

	it("goes there when a group is deleted", async () => {
		const user = renderPage();
		(await button("Actions for group Internal")).focus();
		await user.keyboard("{Enter}");
		await user.click(await menuItem("Delete"));
		const dialog = await screen.findByRole("alertdialog");
		api.groups = [group("g1", "Acme Logistics", 2, ALL_ON_GROUP)];
		await user.click(
			within(dialog).getByRole("button", { name: "Delete group" }),
		);
		await waitFor(() => expect(title()).toHaveFocus());
	});

	it("stays where the user has put it since", async () => {
		let answered = () => {};
		http.put.mockReturnValue(
			new Promise((resolve) => {
				answered = () => resolve({ data: {} });
			}),
		);
		await unstar();
		const other = screen.getByRole("link", { name: "Driver app" });
		other.focus();
		answered();
		await waitFor(() =>
			expect(
				screen.queryByRole("region", { name: "Starred" }),
			).not.toBeInTheDocument(),
		);
		expect(other).toHaveFocus();
	});
});

describe("creating a project", () => {
	async function openDialog() {
		const user = renderPage();
		await user.click(await button("New project"));
		await user.type(await screen.findByLabelText(/^Project name/), "Tracker");
		return user;
	}
	const picker = () =>
		screen.queryByRole("combobox", { name: "Project group" });
	const options = () =>
		screen.getAllByRole("option").map((option) => option.textContent);
	const created = () => http.post.mock.calls[0]?.[1].project_group_id;

	it("has no group choice where there is no group", async () => {
		api.actions = ["projects:create"];
		await openDialog();
		expect(picker()).not.toBeInTheDocument();
	});

	it("puts it in the picked group, or in none", async () => {
		api.actions = ["projects:create"];
		api.groups = [
			group("g1", "Acme Logistics", 0, ["projects:create"]),
			group("g2", "Globex Health", 0, []),
		];
		const user = await openDialog();
		await waitFor(() => expect(picker()).toHaveTextContent("No group"));
		expect(picker()).not.toHaveAccessibleDescription();
		await user.click(picker() as HTMLElement);
		await screen.findByRole("option", { name: "Acme Logistics" });
		expect(options()).toEqual(["No group", "Acme Logistics"]);
		await user.click(screen.getByRole("option", { name: "Acme Logistics" }));
		expect(picker()).toHaveAccessibleDescription(
			"The members of this group get access to the project, with the roles they have in the group.",
		);
		await user.click(await button("Create project"));
		expect(created()).toBe("g1");
	});

	it("asks someone who may only create in groups to choose one", async () => {
		api.groups = [
			group("g1", "Acme Logistics", 0, []),
			group("g3", "Internal", 0, ["projects:create"]),
		];
		const user = await openDialog();
		expect(picker()).toHaveTextContent("Choose a group");
		expect(picker()).toHaveAccessibleDescription(
			"You can only create projects in a group.",
		);
		await user.type(screen.getByLabelText(/^Project name/), "{Enter}");
		expect(await button("Create project")).toBeDisabled();
		expect(http.post).not.toHaveBeenCalled();

		await user.click(picker() as HTMLElement);
		const internal = await screen.findByRole("option", { name: "Internal" });
		expect(options()).toEqual(["Internal"]);
		await user.click(internal);
		await user.click(await button("Create project"));
		expect(created()).toBe("g3");
	});

	it("submits once, stays open while creating, and lists the new project", async () => {
		api.actions = ["projects:create"];
		let answered = () => {};
		http.post.mockReturnValue(
			new Promise((resolve) => {
				answered = () => resolve({ data: { data: {} } });
			}),
		);
		const user = await openDialog();
		await user.keyboard("{Enter}");
		await user.keyboard("{Enter}{Escape}");
		expect(http.post).toHaveBeenCalledTimes(1);
		expect(screen.getByRole("dialog")).toBeInTheDocument();
		api.projects = [project("t", "Tracker")];
		answered();
		await waitFor(() =>
			expect(sections()).toEqual(["All projects (1): Tracker"]),
		);
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
	});

	it("says so when the group is gone", async () => {
		api.actions = ["projects:create"];
		api.groups = [group("g1", "Acme Logistics", 0, ["projects:create"])];
		http.post.mockRejectedValue(refusal(404, "PROJECT_GROUP_NOT_FOUND"));
		const user = await openDialog();
		api.groups = [];
		await user.click(await button("Create project"));
		expect(
			await screen.findByText(/This group no longer exists/),
		).toBeInTheDocument();
	});

	it("still asks for a group when the only one is gone", async () => {
		api.groups = [group("g1", "Acme Logistics", 0, ["projects:create"])];
		http.post.mockRejectedValue(refusal(404, "PROJECT_GROUP_NOT_FOUND"));
		const user = await openDialog();
		await user.click(picker() as HTMLElement);
		await user.click(
			await screen.findByRole("option", { name: "Acme Logistics" }),
		);
		api.groups = [];
		await user.click(await button("Create project"));
		await waitFor(() =>
			expect(screen.queryByText("Acme Logistics")).not.toBeInTheDocument(),
		);
		expect(screen.getByText(/This group no longer exists/)).toBeInTheDocument();
		expect(picker()).toHaveTextContent("Choose a group");
		expect(await button("Create project")).toBeDisabled();
	});
});
