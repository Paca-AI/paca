import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { DocActivityPane } from "@/components/projects/docs/doc-activity-pane";
import type { Plugin } from "@/lib/plugin-api";
import type { RemoteComponentProps } from "@/lib/plugins/loader";
import { PluginRegistryProvider } from "@/lib/plugins/registry";
import {
	type MyProjectAccess,
	myProjectAccessQueryOptions,
} from "@/lib/project-api";

const activityPage = vi.hoisted(() => ({
	items: [
		{
			id: "a1",
			actor_id: "u2",
			actor_name: "Someone",
			activity_type: "task.created",
			content: {},
			created_at: "2026-01-01T00:00:00Z",
		},
	],
	next_cursor: null,
}));
vi.mock("@/lib/interaction-api", async (importOriginal) => ({
	...(await importOriginal<typeof import("@/lib/interaction-api")>()),
	listTaskActivities: () => Promise.resolve(activityPage),
}));
vi.mock("@/lib/doc-api", async (importOriginal) => ({
	...(await importOriginal<typeof import("@/lib/doc-api")>()),
	listActivities: () => Promise.resolve(activityPage),
}));
// The rich text editor does not run in jsdom.
vi.mock("@/components/shared/comment-blocknote", async (importOriginal) => ({
	...(await importOriginal<
		typeof import("@/components/shared/comment-blocknote")
	>()),
	CommentEditor: () => <textarea aria-label="composer" />,
}));

const mounts = vi.hoisted(() => vi.fn());
vi.mock("@/lib/plugins/loader", () => ({
	RemoteComponent: ({ registration, componentProps }: RemoteComponentProps) => {
		useState(() => mounts(registration.component, componentProps));
		return <input aria-label={`form ${registration.component}`} />;
	},
}));

import { TaskActivityPaneWithTabs } from "./activity-pane-with-tabs";

type Registration = {
	component: string;
	label: string;
	order?: number;
	requiredPermission?: string;
};
const NOTES = { component: "Notes", label: "Notes tab", order: 2 };
const FILES = { component: "Files", label: "Files tab", order: 1 };

function plugin(registrations: Registration[], hidden = false): Plugin {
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
				remoteEntryUrl: "/plugins/com.example.sample/assets/remoteEntry.js",
				extensionPoints: registrations.map((r) => ({
					point: "task.detail.tab",
					...r,
				})),
			},
		},
		extension_settings: hidden
			? [
					{
						id: "s1",
						plugin_id: "uuid-1",
						extension_point: "task.detail.tab",
						settings: { hidden: true },
						updated_at: "",
					},
				]
			: [],
	};
}

function setup(
	plugins: Plugin[],
	pane = (taskId: string) => (
		<TaskActivityPaneWithTabs
			projectId="p1"
			taskId={taskId}
			canEdit
			canComment
		/>
	),
	projectActions: string[] = [],
) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false, staleTime: Infinity } },
	});
	const setPlugins = (next: Plugin[]) => client.setQueryData(["plugins"], next);
	setPlugins(plugins);
	client.setQueryData(myProjectAccessQueryOptions("p1").queryKey, {
		actions: projectActions,
	} as MyProjectAccess);
	const ui = (taskId: string) => (
		<QueryClientProvider client={client}>
			<PluginRegistryProvider>{pane(taskId)}</PluginRegistryProvider>
		</QueryClientProvider>
	);
	const view = render(ui("t1"));
	return {
		user: userEvent.setup(),
		setPlugins,
		showTask: (taskId: string) => view.rerender(ui(taskId)),
	};
}

const tab = (name: string) => screen.getByRole("tab", { name });
const panelOf = (element: HTMLElement) =>
	element.closest('[role="tabpanel"]') as HTMLElement;
const filter = () => screen.queryByRole("group", { name: /filter|activity/i });

function expectNoTabs() {
	expect(screen.queryByRole("tablist")).not.toBeInTheDocument();
	expect(screen.queryByRole("tabpanel")).not.toBeInTheDocument();
	expect(screen.getByText("Activity")).toBeInTheDocument();
	expect(screen.getByLabelText("composer")).toBeInTheDocument();
}

describe("task.detail.tab extension point", () => {
	beforeEach(() => {
		mounts.mockClear();
	});

	it("keeps the plain header without registrations", async () => {
		setup([]);
		expectNoTabs();
		await waitFor(() => expect(filter()).toBeInTheDocument());
	});

	it("ignores hidden registrations and ones the user has no permission for", () => {
		setup([
			plugin([NOTES], true),
			plugin([{ ...FILES, requiredPermission: "sample:read" }]),
		]);
		expectNoTabs();
	});

	it("shows a tab to a user whose project role grants its permission", () => {
		setup(
			[plugin([{ ...FILES, requiredPermission: "sample:read" }])],
			undefined,
			["sample:read"],
		);
		expect(tab("Files tab")).toBeInTheDocument();
	});

	it("tells the plugin when the user may not edit the task", async () => {
		const { user } = setup([plugin([NOTES])], (taskId) => (
			<TaskActivityPaneWithTabs
				projectId="p1"
				taskId={taskId}
				canEdit={false}
				canComment
			/>
		));
		await user.click(tab("Notes tab"));
		expect(mounts).toHaveBeenCalledExactlyOnceWith("Notes", {
			projectId: "p1",
			taskId: "t1",
			canEdit: false,
		});
	});

	it("lists the registrations by order after Activity, which is selected", () => {
		setup([plugin([NOTES, FILES])]);
		expect(screen.getAllByRole("tab").map((el) => el.textContent)).toEqual([
			"Activity",
			"Files tab",
			"Notes tab",
		]);
		expect(tab("Activity")).toHaveAttribute("aria-selected", "true");
		expect(tab("Activity")).toHaveAttribute(
			"aria-controls",
			panelOf(screen.getByLabelText("composer")).id,
		);
		expect(mounts).not.toHaveBeenCalled();
	});

	it("keeps the comment box and an opened tab mounted when switching", async () => {
		const { user } = setup([plugin([NOTES, FILES])]);
		await waitFor(() => expect(filter()).toBeInTheDocument());
		const composer = screen.getByLabelText("composer");
		await user.type(composer, "unsent");

		await user.click(tab("Notes tab"));
		expect(mounts).toHaveBeenCalledExactlyOnceWith("Notes", {
			projectId: "p1",
			taskId: "t1",
			canEdit: true,
		});
		const form = screen.getByLabelText("form Notes");
		expect(panelOf(form)).not.toHaveAttribute("inert");
		expect(tab("Notes tab")).toHaveAttribute("aria-controls", panelOf(form).id);
		expect(panelOf(composer)).toHaveAttribute("inert");
		expect(panelOf(composer)).toHaveClass("lg:invisible", "max-lg:hidden");
		expect(filter()).not.toBeInTheDocument();
		await user.type(form, "half-filled");

		await user.click(tab("Activity"));
		expect(screen.getByLabelText("composer")).toBe(composer);
		expect(composer).toHaveValue("unsent");
		expect(panelOf(composer)).not.toHaveAttribute("inert");
		expect(panelOf(form)).toHaveAttribute("inert");
		expect(filter()).toBeInTheDocument();

		await user.click(tab("Notes tab"));
		expect(screen.getByLabelText("form Notes")).toBe(form);
		expect(form).toHaveValue("half-filled");
		expect(mounts).toHaveBeenCalledOnce();
	});

	it("moves between the tabs with the arrow keys", async () => {
		const { user } = setup([plugin([NOTES])]);
		await user.click(tab("Activity"));
		await user.keyboard("{ArrowRight}");
		expect(tab("Notes tab")).toHaveFocus();
		await user.keyboard("{Enter}");
		expect(tab("Notes tab")).toHaveAttribute("aria-selected", "true");
	});

	it("goes back to Activity when another task is shown", async () => {
		const { user, showTask } = setup([plugin([NOTES])]);
		await user.click(tab("Notes tab"));

		showTask("t2");
		expect(tab("Activity")).toHaveAttribute("aria-selected", "true");
		expect(screen.queryByLabelText("form Notes")).not.toBeInTheDocument();

		showTask("t1");
		expect(tab("Activity")).toHaveAttribute("aria-selected", "true");
		expect(mounts).toHaveBeenCalledOnce();
	});

	it("falls back to Activity when the open tab disappears", async () => {
		const { user, setPlugins } = setup([plugin([NOTES, FILES])]);
		const composer = screen.getByLabelText("composer");
		await user.click(tab("Notes tab"));

		act(() => setPlugins([plugin([FILES])]));
		await waitFor(() =>
			expect(tab("Activity")).toHaveAttribute("aria-selected", "true"),
		);
		act(() => setPlugins([]));
		await waitFor(expectNoTabs);
		expect(screen.getByLabelText("composer")).toBe(composer);
	});

	it("does not reopen a tab that disappeared and came back", async () => {
		const { user, setPlugins } = setup([plugin([NOTES, FILES])]);
		await user.click(tab("Notes tab"));
		act(() => setPlugins([plugin([FILES])]));
		await waitFor(() =>
			expect(tab("Activity")).toHaveAttribute("aria-selected", "true"),
		);
		act(() => setPlugins([plugin([NOTES, FILES])]));
		await waitFor(() => expect(tab("Notes tab")).toBeInTheDocument());
		expect(tab("Activity")).toHaveAttribute("aria-selected", "true");
		expect(screen.queryByLabelText("form Notes")).not.toBeInTheDocument();
	});

	it("does not add tabs to the docs activity pane", async () => {
		setup([plugin([NOTES])], () => (
			<DocActivityPane projectId="p1" docId="d1" />
		));
		expectNoTabs();
		await waitFor(() => expect(filter()).toBeInTheDocument());
	});
});
