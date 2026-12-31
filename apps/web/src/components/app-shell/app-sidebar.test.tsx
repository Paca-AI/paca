// The workspace navigation: which items are listed, and which is the current one.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const route = vi.hoisted(() => ({
	pathname: "/home",
	params: {} as { projectId?: string },
}));
const http = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Link: ({
		to,
		children,
		activeProps: _activeProps,
		...rest
	}: {
		to: string;
		children?: ReactNode;
		activeProps?: unknown;
	}) => (
		<a href={to} {...rest}>
			{children}
		</a>
	),
	useNavigate: () => vi.fn(),
	useParams: () => route.params,
	useRouterState: ({ select }: { select: (state: unknown) => unknown }) =>
		select({ location: route }),
}));

vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: http },
}));

vi.mock("@/lib/plugins/registry", () => ({
	usePluginRegistry: () => ({
		getNavItems: () => [],
		getRegistrations: () => [],
	}),
}));
vi.mock("@/lib/plugins/extension-point", () => ({
	ExtensionPoint: () => null,
}));

import { SidebarProvider } from "@/components/ui/sidebar";
import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { currentUserQueryOptions } from "@/lib/auth-api";
import { AppSidebar } from "./app-sidebar";

function renderSidebar(actions: string[]) {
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
}

beforeEach(() => {
	route.params = {};
	http.get.mockReset().mockImplementation(() => new Promise(() => {}));
});

const item = () => screen.queryByRole("link", { name: "Conversations" });

describe("the workspace Conversations item", () => {
	it("is listed with conversations:read", () => {
		renderSidebar(["conversations:read"]);
		expect(item()).toHaveAttribute("href", "/conversations");
	});

	it.each([
		["no permissions", []],
		["conversations:write only", ["conversations:write"]],
	])("is not listed with %s", (_name, actions) => {
		renderSidebar(actions);
		expect(screen.getByRole("link", { name: "Home" })).toBeInTheDocument();
		expect(item()).not.toBeInTheDocument();
	});
});

it.each([
	["/projects", "Projects"],
	["/project-groups/g1", "Projects"],
	["/home", "Home"],
])("marks the item that %s belongs to", (pathname, name) => {
	route.pathname = pathname;
	renderSidebar([]);
	const active = screen
		.getAllByRole("link")
		.filter((link) => link.hasAttribute("data-active"));
	expect(active.map((link) => link.textContent)).toEqual([name]);
});

it("shows the workspace menu for a project the user may not open", async () => {
	route.params = { projectId: "p1" };
	http.get.mockImplementation((url: string) =>
		url === "/projects/p1"
			? Promise.reject({ response: { status: 403 } })
			: new Promise(() => {}),
	);
	renderSidebar(["conversations:read"]);
	expect(await screen.findByRole("link", { name: "Home" })).toBeInTheDocument();
	expect(item()).toHaveAttribute("href", "/conversations");
});

describe("the menu of a document", () => {
	const names = async (actions: string[]) => {
		route.params = { projectId: "p1" };
		const answers: Record<string, unknown> = {
			"/projects/p1": { id: "p1", name: "Apollo" },
			"/projects/p1/members/me/permissions": { actions },
			"/projects/p1/docs/folders": { items: [] },
			"/projects/p1/docs": {
				items: [{ id: "d1", title: "Handbook", folder_id: null }],
			},
		};
		http.get.mockImplementation((url: string) =>
			answers[url]
				? Promise.resolve({ data: { data: answers[url] } })
				: new Promise(() => {}),
		);
		renderSidebar([]);
		const doc = await screen.findByRole("button", { name: "Handbook" });
		const menu = doc.nextElementSibling;
		if (!menu) return [];
		await userEvent.click(menu);
		return (await screen.findAllByRole("menuitem")).map((i) => i.textContent);
	};

	it.each([
		[["docs:read"], []],
		[["docs:read", "docs:write"], ["Rename"]],
		[["docs:read", "docs:delete"], ["Delete"]],
		[
			["docs:read", "docs:write", "docs:delete"],
			["Rename", "Delete"],
		],
	])("with %j offers %j", async (actions, offered) => {
		expect(await names(actions)).toEqual(offered);
	});
});
