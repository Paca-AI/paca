import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { RoleFormDialog } from "@/components/admin/global-roles/RoleFormDialog";
import { NewViewPopover } from "@/components/projects/interactions/new-view-popover";
import { ProjectRoleFormDialog } from "@/components/projects/roles/ProjectRoleFormDialog";
import i18n, { loadLanguage } from "@/i18n";
import { pluginNodeTypesQueryOptions } from "@/lib/automation-api";
import {
	buildNavItems,
	buildRegistryMap,
	collectPluginCustomPermissions,
	type Plugin,
	pluginsQueryOptions,
	type Translations,
} from "@/lib/plugin-api";
import { localizePlugins, useLocalizedPluginNodeTypes } from "./localize";
import { PluginRegistryProvider, usePluginRegistry } from "./registry";

function plugin(translations?: Translations): Plugin {
	const text = { label: "Time", labels: translations };
	return {
		id: "uuid-1",
		name: "sample",
		version: "1.0.0",
		enabled: true,
		installed_at: "",
		updated_at: "",
		manifest: {
			id: "com.example.sample",
			displayName: "Sample",
			version: "1.0.0",
			frontend: {
				remoteEntryUrl: "/plugins/com.example/remoteEntry.js",
				extensionPoints: [
					{ point: "project.page", component: "Page", ...text },
					{ point: "view", component: "TimeView", ...text },
				],
				navItems: [
					{ scope: "project", slug: "time", component: "Page", ...text },
				],
			},
			customPermissions: [
				{
					key: "sample:read",
					scope: "both",
					...text,
					description: "Time",
					descriptions: translations,
				},
			],
		},
	};
}

describe("localizePlugins", () => {
	it.each([
		[
			"the exact locale",
			"pt-BR",
			{ "pt-BR": "Tempo BR", pt: "Tempo" },
			"Tempo BR",
		],
		["the base language", "pt-BR", { pt: "Tempo" }, "Tempo"],
		["the plain text for another language", "fr", { hu: "Idő" }, "Time"],
		["the plain text for another region", "zh-TW", { "zh-CN": "时间" }, "Time"],
		["the plain text for an empty translation", "hu", { hu: "" }, "Time"],
		["the plain text without translations", "hu", undefined, "Time"],
	])("uses %s", (_name, locale, translations, expected) => {
		const plugins = localizePlugins([plugin(translations)], locale);
		expect(buildNavItems(plugins, "project")[0].label).toBe(expected);
		expect(buildRegistryMap(plugins).get("project.page")?.[0].label).toBe(
			expected,
		);
		const [permission] = collectPluginCustomPermissions(plugins, "project");
		expect(permission.label).toBe(expected);
		expect(permission.description).toBe(expected);
	});

	it("translates a label and a description independently", () => {
		const sample = plugin();
		sample.manifest.customPermissions = [
			{
				key: "sample:read",
				label: "Read",
				labels: { hu: "Olvasás" },
				description: "See it",
			},
			{ key: "sample:write", label: "Write", descriptions: { hu: "Írhat" } },
		];
		const permissions = localizePlugins([sample], "hu")[0].manifest
			.customPermissions;
		expect(permissions?.[0]).toMatchObject({
			label: "Olvasás",
			description: "See it",
		});
		expect(permissions?.[1]).toMatchObject({
			label: "Write",
			description: "Írhat",
		});
	});

	it("still falls back to the component name of a registration without a label", () => {
		const sample = plugin();
		sample.manifest.frontend = {
			remoteEntryUrl: "/plugins/com.example/remoteEntry.js",
			extensionPoints: [
				{ point: "view", component: "TimeView", labels: { hu: "Idő" } },
			],
		};
		const label = (locale: string) =>
			buildRegistryMap(localizePlugins([sample], locale)).get("view")?.[0]
				.label;
		expect(label("fr")).toBe("TimeView");
		expect(label("hu")).toBe("Idő");
	});

	it("accepts a plugin without a frontend or permissions", () => {
		const bare = plugin();
		bare.manifest.frontend = undefined;
		bare.manifest.customPermissions = undefined;
		expect(localizePlugins([bare], "hu")).toEqual([bare]);
	});
});

describe("switching the app language", () => {
	afterEach(() => act(() => i18n.changeLanguage("en")));

	async function switchTo(language: "en" | "hu") {
		await loadLanguage(language);
		await act(() => i18n.changeLanguage(language));
	}

	function setup(ui: ReactNode) {
		const client = new QueryClient({
			defaultOptions: { queries: { retry: false, staleTime: Infinity } },
		});
		client.setQueryData(pluginsQueryOptions.queryKey, [plugin({ hu: "Idő" })]);
		client.setQueryData(pluginNodeTypesQueryOptions("p1").queryKey, {
			triggers: [
				{ type: "sample.done", label: "Time", labels: { hu: "Idő" } },
				{ type: "git.push", label: "Git: Push" },
			],
			conditions: [],
			actions: [],
		});
		render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
	}

	it("updates the plugin registry", async () => {
		function Labels() {
			const { getNavItems, getRegistrations } = usePluginRegistry();
			return (
				<>
					<p>nav {getNavItems("project")[0].label}</p>
					<p>point {getRegistrations("project.page")[0].label}</p>
				</>
			);
		}
		setup(
			<PluginRegistryProvider>
				<Labels />
			</PluginRegistryProvider>,
		);
		expect(screen.getByText("nav Time")).toBeInTheDocument();
		expect(screen.getByText("point Time")).toBeInTheDocument();

		await switchTo("hu");
		expect(screen.getByText("nav Idő")).toBeInTheDocument();
		expect(screen.getByText("point Idő")).toBeInTheDocument();

		await switchTo("en");
		expect(screen.getByText("nav Time")).toBeInTheDocument();
	});

	it("updates the automation node types", async () => {
		function Nodes() {
			const { data } = useLocalizedPluginNodeTypes("p1");
			return <p>{data?.triggers.map((n) => n.label).join(", ")}</p>;
		}
		setup(<Nodes />);
		expect(screen.getByText("Time, Git: Push")).toBeInTheDocument();
		await switchTo("hu");
		expect(screen.getByText("Idő, Git: Push")).toBeInTheDocument();
	});

	it.each([
		["workspace", <RoleFormDialog key="w" open onOpenChange={() => {}} />],
		[
			"project",
			<ProjectRoleFormDialog
				key="p"
				projectId="p1"
				open
				onOpenChange={() => {}}
			/>,
		],
	])("updates the %s role editor and keeps the edits", async (_name, dialog) => {
		setup(dialog);
		const toggle = screen.getByRole("switch", { name: "Time" });
		expect(screen.getByText("Time (Sample)")).toBeInTheDocument();
		fireEvent.click(toggle);
		expect(toggle).toBeChecked();

		await switchTo("hu");
		expect(screen.getByRole("switch", { name: "Idő" })).toBeChecked();
		expect(screen.getByText("Idő (Sample)")).toBeInTheDocument();
	});

	it("updates a view type already picked for a new view", async () => {
		const onSubmit = vi.fn().mockResolvedValue(undefined);
		function Picker() {
			const { getRegistrations } = usePluginRegistry();
			return (
				<NewViewPopover
					onSubmit={onSubmit}
					pluginRegistrations={getRegistrations("view")}
				/>
			);
		}
		setup(
			<PluginRegistryProvider>
				<Picker />
			</PluginRegistryProvider>,
		);
		fireEvent.click(screen.getByRole("button", { name: "Add view" }));
		fireEvent.click(await screen.findByRole("button", { name: "Time" }));
		expect(screen.getByRole("textbox")).toHaveAttribute(
			"placeholder",
			"New Time",
		);

		await switchTo("hu");
		expect(screen.getByRole("textbox")).toHaveAttribute(
			"placeholder",
			"Új nézet: Idő",
		);
		fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
		await waitFor(() =>
			expect(onSubmit).toHaveBeenCalledWith(
				"Új nézet: Idő",
				"Plugin",
				expect.objectContaining({ component: "TimeView" }),
			),
		);
	});
});
