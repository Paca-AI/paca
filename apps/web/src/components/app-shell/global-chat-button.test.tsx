// The authenticated layout mounts the floating global chat only for someone who
// can both read and write global conversations. (The test lives here because
// every file under src/routes is taken for a route.)

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import { type ReactNode, Suspense } from "react";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	pathname: "/home",
	floatMounted: vi.fn(),
}));

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Outlet: () => <div>page</div>,
	useRouterState: ({ select }: { select: (state: unknown) => unknown }) =>
		select({ location: { pathname: mocks.pathname } }),
}));

const pass = ({ children }: { children?: ReactNode }) => <>{children}</>;

vi.mock("@/components/app-shell/app-sidebar", () => ({
	AppSidebar: () => null,
}));
vi.mock("@/components/app-shell/global-search", () => ({
	GlobalSearchDialog: () => null,
}));
vi.mock("@/components/app-shell/notification-bell", () => ({
	NotificationBell: () => null,
}));
vi.mock("@/lib/plugins/registry", () => ({ PluginRegistryProvider: pass }));
vi.mock("@/lib/shortcuts/provider", () => ({ ShortcutProvider: pass }));
vi.mock("@/hooks/use-notification-catch-up", () => ({
	useNotificationCatchUp: () => {},
}));
vi.mock("@/lib/socket-client", () => ({
	connectSocket: () => ({ on: () => {}, off: () => {} }),
	disconnectSocket: () => {},
	getSocket: () => null,
	reconnectSocketIfDown: () => {},
}));
vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get: () => new Promise(() => {}) } },
	onTokenRefreshed: () => () => {},
}));
vi.mock("@/components/projects/ai-chat-float-global", () => ({
	GlobalAIChatFloat: () => {
		mocks.floatMounted();
		return <button type="button">Chat with an agent</button>;
	},
}));

import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { currentUserQueryOptions } from "@/lib/auth-api";
import { Route } from "@/routes/_authenticated";

// The router plugin splits route components into lazy chunks; load it up front.
const Layout = Route.options.component as (() => ReactNode) & {
	preload?: () => Promise<void>;
};
beforeAll(async () => {
	await Layout.preload?.();
	await import("@/components/projects/ai-chat-float-global");
});

/** `actions` undefined: the permissions are still loading. */
async function renderLayout(actions?: string[]) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false, staleTime: Infinity } },
	});
	client.setQueryData(currentUserQueryOptions.queryKey, {
		id: "u1",
		username: "ana",
	} as never);
	if (actions) {
		client.setQueryData(myPermissionsQueryOptions.queryKey, actions);
	}
	render(
		<QueryClientProvider client={client}>
			<Suspense fallback={null}>
				<Layout />
			</Suspense>
		</QueryClientProvider>,
	);
	await screen.findByText("page");
	// Lets the lazy chat chunk resolve, so "not there" means not mounted.
	await act(() => vi.dynamicImportSettled());
}

beforeEach(() => {
	mocks.pathname = "/home";
	mocks.floatMounted.mockReset();
});

describe("the floating global chat button", () => {
	it("shows with conversations:read and conversations:write", async () => {
		await renderLayout(["conversations:read", "conversations:write"]);
		expect(
			await screen.findByRole("button", { name: "Chat with an agent" }),
		).toBeInTheDocument();
	});

	it.each([
		["no permissions", []],
		["conversations:read only", ["conversations:read"]],
		["conversations:write only", ["conversations:write"]],
		["permissions still loading", undefined],
	])("is not mounted with %s", async (_name, actions) => {
		await renderLayout(actions);
		expect(mocks.floatMounted).not.toHaveBeenCalled();
	});

	it("stays off the Conversations page and project pages", async () => {
		mocks.pathname = "/conversations";
		await renderLayout(["*"]);
		expect(mocks.floatMounted).not.toHaveBeenCalled();
	});
});
