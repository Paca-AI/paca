// When the home page shows its AI Agents card. (The test lives here because
// every file under src/routes is taken for a route.)

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { type ReactNode, Suspense } from "react";
import { beforeAll, describe, expect, it, vi } from "vitest";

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
import { workspaceStatsQueryOptions } from "@/lib/project-api";
import { Route } from "@/routes/_authenticated/home";

// The router plugin splits route components into lazy chunks; load it up front.
const HomePage = Route.options.component as (() => ReactNode) & {
	preload?: () => Promise<void>;
};
beforeAll(async () => {
	await HomePage.preload?.();
});

async function renderHome(agentCount: number, actions: string[]) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false, staleTime: Infinity } },
	});
	client.setQueryData(myPermissionsQueryOptions.queryKey, actions);
	client.setQueryData(workspaceStatsQueryOptions().queryKey, {
		open_task_count: 0,
		team_member_count: 0,
		ai_agent_count: agentCount,
	});
	render(
		<QueryClientProvider client={client}>
			<Suspense fallback={null}>
				<HomePage />
			</Suspense>
		</QueryClientProvider>,
	);
	await screen.findByText("Team Members");
}

const card = () => screen.queryByText("AI Agents");

describe("the home AI Agents card", () => {
	it.each<[string, number, string[]]>([
		["there are agents in the caller's projects", 2, []],
		["the caller can see global agents", 0, ["agents:read"]],
		[
			"the caller has global chat",
			0,
			["conversations:read", "conversations:write"],
		],
	])("shows when %s", async (_name, count, actions) => {
		await renderHome(count, actions);
		expect(card()).toBeInTheDocument();
	});

	it.each<[string, string[]]>([
		["no permissions", []],
		["global chat read-only", ["conversations:read"]],
	])("is hidden at zero agents with %s", async (_name, actions) => {
		await renderHome(0, actions);
		expect(card()).not.toBeInTheDocument();
	});
});
