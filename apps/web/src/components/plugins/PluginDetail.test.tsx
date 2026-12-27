import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	listMarketplace: vi.fn(),
	list: vi.fn(),
	hosts: vi.fn(),
	approveKeys: vi.fn(),
	setEnabled: vi.fn(),
	uninstall: vi.fn(),
	approveHost: vi.fn(),
	removeHost: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
	Link: ({ children }: { children: ReactNode }) => <a href="/">{children}</a>,
}));

vi.mock("@/lib/plugin-api", async () => ({
	...(await vi.importActual<typeof import("@/lib/plugin-api")>(
		"@/lib/plugin-api",
	)),
	approvePluginConfigKeys: mocks.approveKeys,
	setPluginEnabled: mocks.setEnabled,
	uninstallPlugin: mocks.uninstall,
	approvePluginOutboundHost: mocks.approveHost,
	removePluginOutboundHost: mocks.removeHost,
	marketplacePluginsQueryOptions: {
		queryKey: ["plugins", "marketplace"],
		queryFn: mocks.listMarketplace,
	},
	pluginsQueryOptions: { queryKey: ["plugins"], queryFn: mocks.list },
	pluginOutboundHostsQueryOptions: {
		queryKey: ["plugins", "outbound-hosts"],
		queryFn: mocks.hosts,
	},
}));

import { PluginDetail } from "./PluginDetail";

const NAME = "com.example.local";

const plugin = (extra: object = {}) => ({
	id: "p1",
	name: NAME,
	version: "1.0.0",
	manifest: {
		id: NAME,
		displayName: "Local",
		version: "1.0.0",
		backend: { allowedOutboundDomains: ["api.example.com"] },
	},
	enabled: true,
	installed_at: "2026-01-01T00:00:00Z",
	updated_at: "2026-01-01T00:00:00Z",
	...extra,
});

const host = (name: string, status: string) => ({
	plugin_id: "p1",
	plugin_name: NAME,
	host: name,
	status,
	requested_at: "2026-01-01T00:00:00Z",
});

function renderDetail(onRemoved = vi.fn()) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false, gcTime: 0 } },
	});
	render(
		<QueryClientProvider client={client}>
			<PluginDetail name={NAME} onRemoved={onRemoved} />
		</QueryClientProvider>,
	);
	return onRemoved;
}

const click = async (role: string, name: string | RegExp) =>
	userEvent.click(await screen.findByRole(role, { name }));

describe("PluginDetail", () => {
	beforeEach(() => {
		vi.resetAllMocks();
		mocks.listMarketplace.mockResolvedValue([]);
		mocks.list.mockResolvedValue([plugin()]);
		mocks.hosts.mockResolvedValue([]);
		for (const m of [
			mocks.approveKeys,
			mocks.setEnabled,
			mocks.uninstall,
			mocks.approveHost,
			mocks.removeHost,
		]) {
			m.mockResolvedValue({});
		}
	});

	it("approves a requested host and revokes an approved one", async () => {
		mocks.hosts.mockResolvedValue([
			host("new.example.com", "pending"),
			host("old.example.com", "approved"),
		]);
		renderDetail();

		await click("button", "Approve new.example.com");
		await waitFor(() =>
			expect(mocks.approveHost.mock.calls[0]?.[0]).toEqual({
				pluginId: "p1",
				host: "new.example.com",
			}),
		);
		expect(
			screen.queryByRole("button", { name: "Approve old.example.com" }),
		).toBeNull();
		await click("button", "Remove old.example.com");
		await waitFor(() => expect(mocks.removeHost).toHaveBeenCalled());
		expect(screen.getByText("api.example.com")).toBeInTheDocument();
	});

	it("approves the permissions a plugin is waiting for", async () => {
		mocks.list.mockResolvedValue([
			plugin({ pending_config_keys: ["ENCRYPTION_KEY"] }),
		]);
		renderDetail();

		await click("button", "Approve");
		await click("button", "Allow");

		await waitFor(() =>
			expect(mocks.approveKeys.mock.calls[0]?.[0]).toEqual({
				pluginId: "p1",
				approved_config_keys: ["ENCRYPTION_KEY"],
			}),
		);
	});

	it("disables a plugin from its switch", async () => {
		renderDetail();

		await click("switch", "Enabled");

		await waitFor(() =>
			expect(mocks.setEnabled.mock.calls[0]?.[0]).toEqual({
				pluginId: "p1",
				enabled: false,
			}),
		);
	});

	it("uninstalls only after confirmation, then leaves the page", async () => {
		const onRemoved = renderDetail();

		await click("button", "Uninstall");
		expect(mocks.uninstall).not.toHaveBeenCalled();
		await click("button", "Uninstall");

		await waitFor(() => expect(onRemoved).toHaveBeenCalled());
		expect(mocks.uninstall.mock.calls[0]?.[0]).toBe("p1");
	});

	it("opens on Access when a waiting host loads after the plugin", async () => {
		mocks.hosts.mockImplementation(
			() =>
				new Promise((resolve) =>
					setTimeout(() => resolve([host("new.example.com", "pending")]), 50),
				),
		);
		renderDetail();

		expect(
			await screen.findByRole("button", { name: "Approve new.example.com" }),
		).toBeInTheDocument();
	});

	it("marks only the wildcards nobody approved", async () => {
		mocks.list.mockResolvedValue([
			plugin({
				manifest: {
					id: NAME,
					displayName: "Local",
					version: "1.0.0",
					backend: {
						allowedOutboundDomains: ["*.approved.com", "*.waiting.com"],
					},
				},
				granted_config_keys: ["outbound:*.approved.com"],
			}),
		]);
		renderDetail();

		await click("tab", "Access");

		const row = (entry: string) => screen.getByText(entry).closest("li");
		expect(row("*.waiting.com")).toHaveTextContent("Waiting for approval");
		expect(row("*.approved.com")).not.toHaveTextContent("Waiting for approval");
	});
});
