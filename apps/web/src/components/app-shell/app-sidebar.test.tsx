// The workspace navigation: which items are listed, and which is the current one.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";

const route = vi.hoisted(() => ({ pathname: "/home" }));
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
	useParams: () => ({}),
	useRouterState: ({ select }: { select: (state: unknown) => unknown }) =>
		select({ location: route }),
}));

vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get: () => new Promise(() => {}) } },
}));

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
