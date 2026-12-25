// What the project switcher lists: a shortlist once there are project groups,
// every project otherwise.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Link: ({
		to,
		params,
		children,
		...rest
	}: {
		to: string;
		params?: { projectId: string };
		children?: ReactNode;
	}) => (
		<a href={to.replace("$projectId", params?.projectId ?? "")} {...rest}>
			{children}
		</a>
	),
	useNavigate: () => vi.fn(),
	useParams: () => ({}),
	useRouterState: ({ select }: { select: (state: unknown) => unknown }) =>
		select({ location: { pathname: "/home" } }),
}));

const { get } = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get } } }));

vi.mock("@/lib/plugins/registry", () => ({
	usePluginRegistry: () => ({ getNavItems: () => [] }),
}));
vi.mock("@/lib/plugins/extension-point", () => ({
	ExtensionPoint: () => null,
}));

import { SidebarProvider } from "@/components/ui/sidebar";
import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { currentUserQueryOptions } from "@/lib/auth-api";
import { AppSidebar } from "./app-sidebar";

const project = (id: string, name: string, groupId: string | null = null) => ({
	id,
	name,
	description: "",
	task_id_prefix: name.slice(0, 3).toUpperCase(),
	project_group_id: groupId,
	settings: {},
	created_at: "2026-01-01T00:00:00Z",
});
const PORTAL = project("p1", "Customer portal", "g1");
const WEBSHOP = project("p2", "Webshop");
const BOOTH = project("p3", "Booth demo");
const GROUPS = [
	{ id: "g1", name: "Acme Logistics", project_count: 1, actions: [] },
];

/** The answers of the API; an Error fails the request. */
let answers: Record<string, unknown>;
beforeEach(() => {
	get.mockClear();
	answers = {
		"/projects": {
			items: [WEBSHOP, PORTAL, BOOTH],
			total: 3,
			page: 1,
			page_size: 50,
		},
		"/project-groups": { items: GROUPS },
		"/users/me/project-shortlist": { starred: [], recent: [] },
	};
	get.mockImplementation((url: string) => {
		const answer = answers[url];
		if (answer instanceof Error) return Promise.reject(answer);
		return answer
			? Promise.resolve(answer).then((data) => ({ data: { data } }))
			: new Promise(() => {});
	});
});

async function openSwitcher(actions: string[] = []) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false, staleTime: Infinity } },
	});
	client.setQueryData(currentUserQueryOptions.queryKey, {
		id: "u1",
		username: "ana",
		full_name: "Ana Ruiz",
		roles: [],
	} as never);
	client.setQueryData(myPermissionsQueryOptions.queryKey, actions);
	render(
		<QueryClientProvider client={client}>
			<SidebarProvider>
				<AppSidebar />
			</SidebarProvider>
		</QueryClientProvider>,
	);
	await userEvent.click(screen.getByRole("button", { name: /paca/ }));
	return await screen.findByRole("menu");
}

/** The section headings and entries of the menu, top to bottom. */
const lines = (menu: HTMLElement) =>
	[
		...menu.querySelectorAll(
			'[data-slot="dropdown-menu-label"], [role="menuitem"] p, [role="menuitem"] > span',
		),
	]
		.map((el) => el.textContent)
		.filter(Boolean);

const FULL_LIST = [
	"Your Projects",
	"Webshop",
	"Customer portal",
	"Booth demo",
	"New project",
];

describe("the project switcher", () => {
	it("lists every project, as before, where there are no groups", async () => {
		answers["/project-groups"] = { items: [] };
		answers["/users/me/project-shortlist"] = {
			starred: [WEBSHOP],
			recent: [BOOTH],
		};
		const menu = await openSwitcher(["projects:create"]);
		await waitFor(() => expect(lines(menu)).toEqual(FULL_LIST));
	});

	it("lists every project while nothing is starred or opened yet", async () => {
		const menu = await openSwitcher(["projects:create"]);
		await waitFor(() =>
			expect(lines(menu)).toEqual([
				"Your Projects",
				"Webshop",
				"Customer portal",
				"Acme Logistics",
				"Booth demo",
				"New project",
			]),
		);
	});

	it("shows starred, then recent, in the server's order, then the way to the rest", async () => {
		answers["/users/me/project-shortlist"] = {
			starred: [WEBSHOP, PORTAL],
			recent: [BOOTH],
		};
		const menu = await openSwitcher(["projects:create"]);
		await waitFor(() =>
			expect(lines(menu)).toEqual([
				"Starred",
				"Webshop",
				"Customer portal",
				"Acme Logistics",
				"Recent",
				"Booth demo",
				"All Projects",
				"New project",
			]),
		);
		expect(
			within(menu).getByRole("menuitem", { name: "All Projects" }),
		).toHaveAttribute("href", "/projects");
		expect(
			within(menu).getByRole("menuitem", { name: /Customer portal/ }),
		).toHaveAttribute("href", "/projects/p1");
	});

	it.each([
		"/project-groups",
		"/users/me/project-shortlist",
	])("lists nothing until %s has answered, so entries never change under the pointer", async (url) => {
		answers["/users/me/project-shortlist"] = {
			starred: [WEBSHOP],
			recent: [],
		};
		const answer = answers[url];
		let arrive = () => {};
		answers[url] = new Promise((resolve) => {
			arrive = () => resolve(answer);
		});
		const menu = await openSwitcher();
		await expect(
			within(menu).findAllByRole("menuitem", {}, { timeout: 200 }),
		).rejects.toThrow();
		arrive();
		await waitFor(() =>
			expect(lines(menu)).toEqual(["Starred", "Webshop", "All Projects"]),
		);
	});

	it("offers a new project to someone who may only create one in a group", async () => {
		answers["/project-groups"] = {
			items: [{ ...GROUPS[0], actions: ["projects:create"] }],
		};
		const menu = await openSwitcher();
		expect(
			await within(menu).findByRole("menuitem", { name: "New project" }),
		).toBeInTheDocument();
	});

	it("leaves out a section with nothing in it", async () => {
		answers["/users/me/project-shortlist"] = { starred: [], recent: [BOOTH] };
		const menu = await openSwitcher();
		await waitFor(() =>
			expect(lines(menu)).toEqual(["Recent", "Booth demo", "All Projects"]),
		);
	});

	it("asks for every project only when it lists them", async () => {
		answers["/users/me/project-shortlist"] = {
			starred: [WEBSHOP],
			recent: [],
		};
		const menu = await openSwitcher();
		await within(menu).findByRole("menuitem", { name: "All Projects" });
		expect(get.mock.calls.map(([url]) => url)).not.toContain("/projects");
	});

	it("does not say that there are no projects before they have arrived", async () => {
		const projects = answers["/projects"];
		let arrive = () => {};
		answers["/projects"] = new Promise((resolve) => {
			arrive = () => resolve(projects);
		});
		const menu = await openSwitcher();
		await waitFor(() =>
			expect(get.mock.calls.map(([url]) => url)).toContain("/projects"),
		);
		expect(within(menu).queryByText("No projects yet")).not.toBeInTheDocument();
		expect(within(menu).getByRole("status")).toBeInTheDocument();
		arrive();
		expect(await within(menu).findAllByRole("menuitem")).toHaveLength(3);
	});

	it.each([
		"/project-groups",
		"/users/me/project-shortlist",
	])("falls back to every project when %s fails", async (url) => {
		answers["/users/me/project-shortlist"] = {
			starred: [WEBSHOP],
			recent: [],
		};
		answers[url] = new Error("down");
		const menu = await openSwitcher();
		await waitFor(() => expect(lines(menu)[0]).toBe("Your Projects"));
		expect(within(menu).getAllByRole("menuitem")).toHaveLength(3);
	});
});

it("links the Projects page from the workspace navigation", async () => {
	await openSwitcher();
	expect(
		screen.getByRole("link", { name: "Projects", hidden: true }),
	).toHaveAttribute("href", "/projects");
});
