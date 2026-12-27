import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const {
	mockListMarketplacePlugins,
	mockListPlugins,
	mockInstallMarketplacePlugin,
	mockUninstallPlugin,
	mockUpgradePlugin,
	mockApprovePluginConfigKeys,
} = vi.hoisted(() => ({
	mockListMarketplacePlugins: vi.fn(),
	mockListPlugins: vi.fn(),
	mockInstallMarketplacePlugin: vi.fn(),
	mockUninstallPlugin: vi.fn(),
	mockUpgradePlugin: vi.fn(),
	mockApprovePluginConfigKeys: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
	Link: ({ children }: { children: ReactNode }) => <a href="/">{children}</a>,
}));

vi.mock("@/lib/plugin-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/plugin-api")>(
			"@/lib/plugin-api",
		);
	return {
		...actual,
		listMarketplacePlugins: mockListMarketplacePlugins,
		listPlugins: mockListPlugins,
		installMarketplacePlugin: mockInstallMarketplacePlugin,
		uninstallPlugin: mockUninstallPlugin,
		upgradePlugin: mockUpgradePlugin,
		approvePluginConfigKeys: mockApprovePluginConfigKeys,
		marketplacePluginsQueryOptions: {
			queryKey: ["plugins", "marketplace"],
			queryFn: mockListMarketplacePlugins,
			retry: false,
		},
		pluginsQueryOptions: {
			queryKey: ["plugins"],
			queryFn: mockListPlugins,
			retry: false,
		},
	};
});

import type { MarketplacePlugin } from "@/lib/plugin-api";
import { PluginMarketplaceGrid } from "./PluginMarketplaceGrid";

// ── Helpers ───────────────────────────────────────────────────────────────────

function makeQueryClient() {
	return new QueryClient({
		defaultOptions: {
			mutations: { retry: false },
			queries: { retry: false, gcTime: 0 },
		},
	});
}

function Wrapper({ children }: { children: ReactNode }) {
	return (
		<QueryClientProvider client={makeQueryClient()}>
			{children}
		</QueryClientProvider>
	);
}

const examplePlugin: MarketplacePlugin = {
	name: "com.paca.example",
	display_name: "Plugin SDK Hello World",
	description: "Hello world examples for every Paca plugin SDK feature.",
	version: "0.1.0",
	artifacts: {
		manifest_tar_gz_url: "https://example.com/manifest.tar.gz",
	},
};

function renderPanel() {
	render(
		<Wrapper>
			<PluginMarketplaceGrid />
		</Wrapper>,
	);
}

// ── Tests ─────────────────────────────────────────────────────────────────────

describe("PluginMarketplaceGrid", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mockListMarketplacePlugins.mockResolvedValue([examplePlugin]);
		mockListPlugins.mockResolvedValue([]);
	});

	it("installs a plugin when Install is clicked", async () => {
		mockInstallMarketplacePlugin.mockResolvedValue({});
		renderPanel();

		await screen.findByText("Plugin SDK Hello World");
		await userEvent.click(screen.getByRole("button", { name: /install/i }));

		await waitFor(() => {
			expect(mockInstallMarketplacePlugin).toHaveBeenCalled();
		});
		expect(mockInstallMarketplacePlugin.mock.calls[0][0]).toEqual({
			name: "com.paca.example",
			enabled: true,
		});
	});

	it("shows a translated, interpolated message when install fails due to an incompatible host version", async () => {
		mockInstallMarketplacePlugin.mockRejectedValue({
			response: {
				data: {
					error_code: "PLUGIN_INCOMPATIBLE_HOST_VERSION",
					error:
						'plugin "com.paca.example" requires Paca v0.11.2 or later (running v0.10.0)',
					error_details: {
						plugin_id: "com.paca.example",
						required_version: "v0.11.2",
						host_version: "v0.10.0",
					},
				},
			},
		});
		renderPanel();

		await screen.findByText("Plugin SDK Hello World");
		await userEvent.click(screen.getByRole("button", { name: /install/i }));

		await waitFor(() => {
			expect(
				screen.getByText(
					"This plugin requires Paca v0.11.2 or later — you're running v0.10.0.",
				),
			).toBeInTheDocument();
		});
	});

	it("falls back to the generic incompatible-version message when error_details is missing", async () => {
		mockInstallMarketplacePlugin.mockRejectedValue({
			response: {
				data: {
					error_code: "PLUGIN_INCOMPATIBLE_HOST_VERSION",
					error: "plugin requires a newer Paca version",
				},
			},
		});
		renderPanel();

		await screen.findByText("Plugin SDK Hello World");
		await userEvent.click(screen.getByRole("button", { name: /install/i }));

		await waitFor(() => {
			expect(
				screen.getByText(
					"This plugin requires a newer version of Paca than you're running.",
				),
			).toBeInTheDocument();
		});
	});

	it("shows a generic message when install fails without a recognizable error code", async () => {
		mockInstallMarketplacePlugin.mockRejectedValue(new Error("network down"));
		renderPanel();

		await screen.findByText("Plugin SDK Hello World");
		await userEvent.click(screen.getByRole("button", { name: /install/i }));

		await waitFor(() => {
			expect(
				screen.getByText("Something went wrong. Please try again."),
			).toBeInTheDocument();
		});
	});

	it("clears a previous install error once a retry succeeds", async () => {
		const errorText =
			"This plugin requires a newer version of Paca than you're running.";
		mockInstallMarketplacePlugin.mockRejectedValueOnce({
			response: {
				data: {
					error_code: "PLUGIN_INCOMPATIBLE_HOST_VERSION",
					error: "plugin requires a newer Paca version",
				},
			},
		});
		renderPanel();

		await screen.findByText("Plugin SDK Hello World");
		await userEvent.click(screen.getByRole("button", { name: /install/i }));
		await screen.findByText(errorText);

		mockInstallMarketplacePlugin.mockResolvedValueOnce({});
		await userEvent.click(screen.getByRole("button", { name: /install/i }));

		await waitFor(() => {
			expect(screen.queryByText(errorText)).not.toBeInTheDocument();
		});
	});

	describe("legacy permissions warning", () => {
		const installed = (legacy: boolean) => ({
			id: "pl-1",
			name: "com.paca.example",
			version: "0.1.0",
			manifest: {
				id: "com.paca.example",
				displayName: "Example",
				version: "0.1.0",
			},
			enabled: true,
			legacy_permissions: legacy,
			installed_at: "2026-01-01T00:00:00.000Z",
			updated_at: "2026-01-01T00:00:00.000Z",
		});

		it("warns on an installed plugin that still uses requirePermissions", async () => {
			mockListPlugins.mockResolvedValue([installed(true)]);
			renderPanel();

			await screen.findByText("Plugin SDK Hello World");
			expect(
				await screen.findByText("Uses old permissions"),
			).toBeInTheDocument();
			expect(screen.getByRole("alert")).toHaveTextContent(/requireActions/);
		});

		it("shows no warning for an installed plugin that uses requireActions", async () => {
			mockListPlugins.mockResolvedValue([installed(false)]);
			renderPanel();

			await screen.findByText("Plugin SDK Hello World");
			await screen.findByText("Installed");
			expect(
				screen.queryByText("Uses old permissions"),
			).not.toBeInTheDocument();
			expect(screen.queryByRole("alert")).not.toBeInTheDocument();
		});

		it("shows no warning for a plugin that is not installed", async () => {
			renderPanel();

			await screen.findByText("Plugin SDK Hello World");
			expect(
				screen.queryByText("Uses old permissions"),
			).not.toBeInTheDocument();
		});
	});

	describe("encryption key approval", () => {
		const asks = {
			...examplePlugin,
			requested_config_keys: ["ENCRYPTION_KEY"],
		};

		it("installs only after the administrator allows it", async () => {
			mockListMarketplacePlugins.mockResolvedValue([asks]);
			mockInstallMarketplacePlugin.mockResolvedValue({});
			renderPanel();

			expect(
				await screen.findByText(
					"Requests access to: the key that decrypts the secrets Paca stores (ENCRYPTION_KEY)",
				),
			).toBeInTheDocument();
			await userEvent.click(screen.getByRole("button", { name: /install/i }));
			expect(mockInstallMarketplacePlugin).not.toHaveBeenCalled();
			await userEvent.click(screen.getByRole("button", { name: "Allow" }));

			await waitFor(() => {
				expect(mockInstallMarketplacePlugin).toHaveBeenCalled();
			});
			expect(mockInstallMarketplacePlugin.mock.calls[0][0]).toEqual({
				name: "com.paca.example",
				enabled: true,
				approved_config_keys: ["ENCRYPTION_KEY"],
			});
		});

		it("installs nothing when the administrator cancels", async () => {
			mockListMarketplacePlugins.mockResolvedValue([asks]);
			renderPanel();

			await screen.findByText("Plugin SDK Hello World");
			await userEvent.click(screen.getByRole("button", { name: /install/i }));
			await userEvent.click(screen.getByRole("button", { name: "Cancel" }));

			expect(mockInstallMarketplacePlugin).not.toHaveBeenCalled();
		});

		it("asks when only the server knows the plugin needs the key", async () => {
			mockInstallMarketplacePlugin.mockRejectedValueOnce({
				response: {
					data: {
						error_code: "PLUGIN_PERMISSION_APPROVAL_REQUIRED",
						error_details: { config_keys: "ENCRYPTION_KEY" },
					},
				},
			});
			mockInstallMarketplacePlugin.mockResolvedValue({});
			renderPanel();

			await screen.findByText("Plugin SDK Hello World");
			await userEvent.click(screen.getByRole("button", { name: /install/i }));
			await userEvent.click(
				await screen.findByRole("button", { name: "Allow" }),
			);

			await waitFor(() => {
				expect(mockInstallMarketplacePlugin).toHaveBeenCalledTimes(2);
			});
			expect(mockInstallMarketplacePlugin.mock.calls[1][0]).toMatchObject({
				approved_config_keys: ["ENCRYPTION_KEY"],
			});
		});

		it("says what each permission allows and keeps earlier approvals", async () => {
			mockListMarketplacePlugins.mockResolvedValue([asks]);
			mockInstallMarketplacePlugin.mockRejectedValueOnce({
				response: {
					data: {
						error_code: "PLUGIN_PERMISSION_APPROVAL_REQUIRED",
						error_details: {
							config_keys:
								"sensitive_field:users.password_hash,outbound:*,email.send,users.password_set_token.issue",
						},
					},
				},
			});
			mockInstallMarketplacePlugin.mockResolvedValue({});
			renderPanel();

			await screen.findByText("Plugin SDK Hello World");
			await userEvent.click(screen.getByRole("button", { name: /install/i }));
			await userEvent.click(screen.getByRole("button", { name: "Allow" }));
			expect(
				(await screen.findAllByRole("listitem")).map((li) => li.textContent),
			).toEqual([
				"the secret data in users.password_hash",
				"sending data to any host on the internet",
				"sending email through any mail server it chooses",
				"creating tokens that set a user's password",
			]);
			await userEvent.click(screen.getByRole("button", { name: "Allow" }));

			await waitFor(() => {
				expect(mockInstallMarketplacePlugin).toHaveBeenCalledTimes(2);
			});
			expect(
				mockInstallMarketplacePlugin.mock.calls[1][0].approved_config_keys,
			).toEqual([
				"ENCRYPTION_KEY",
				"sensitive_field:users.password_hash",
				"outbound:*",
				"email.send",
				"users.password_set_token.issue",
			]);
		});
	});
});
