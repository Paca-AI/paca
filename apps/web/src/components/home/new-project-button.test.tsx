// Who gets the home page's New Project button. (The test lives here because
// every file under src/routes is taken for a route.)

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { type ReactNode, Suspense } from "react";
import { beforeAll, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Link: ({ children }: { children?: ReactNode }) => <a href="/">{children}</a>,
}));
vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get: () => new Promise(() => {}) } },
}));
vi.mock("@/components/home/UpdateBanner", () => ({ UpdateBanner: () => null }));
vi.mock("@/components/home/LegacyPluginsBanner", () => ({
	LegacyPluginsBanner: () => null,
}));

import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { projectGroupsQueryOptions } from "@/lib/project-group-api";
import { Route } from "@/routes/_authenticated/home";

const HomePage = Route.options.component as (() => ReactNode) & {
	preload?: () => Promise<void>;
};
beforeAll(async () => {
	await HomePage.preload?.();
});

it.each([
	["everywhere", ["projects:create"], [], true],
	["in one group", [], ["projects:create"], true],
	["nowhere", [], ["project_groups:read"], false],
])("for someone who may create projects %s", async (_name, actions, onGroup, shown) => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false, staleTime: Infinity } },
	});
	client.setQueryData(myPermissionsQueryOptions.queryKey, actions);
	client.setQueryData(projectGroupsQueryOptions.queryKey, [
		{ id: "g1", name: "Acme Logistics", project_count: 0, actions: onGroup },
	]);
	render(
		<QueryClientProvider client={client}>
			<Suspense fallback={null}>
				<HomePage />
			</Suspense>
		</QueryClientProvider>,
	);
	await screen.findByText("Team Members");
	expect(screen.queryAllByRole("button", { name: "New Project" })).toHaveLength(
		shown ? 1 : 0,
	);
});
