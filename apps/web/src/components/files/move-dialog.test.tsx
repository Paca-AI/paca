import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { FileNode } from "@/lib/files-api";
import { MoveDialog } from "./file-dialogs";

const get = vi.fn();
vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get: (...a: unknown[]) => get(...a) } },
}));
vi.mock("@tanstack/react-router", () => ({ Link: () => null }));

const folder = (id: string, parent_id: string | null, system?: string) =>
	({
		id,
		parent_id,
		name: id,
		kind: "folder",
		system,
		locked: !!system,
	}) as FileNode;
const file = (id: string, parent_id: string | null) =>
	({ id, parent_id, name: id, kind: "file", locked: false }) as FileNode;

// Reports, and Task attachments / PACA-1 / (Designs, Notes)
const NODES = [
	folder("Reports", null),
	folder("Task attachments", null, "task_attachments"),
	folder("PACA-1", "Task attachments", "task"),
	folder("Designs", "PACA-1"),
	folder("Notes", "PACA-1"),
];
const pathTo = (id: string | null): FileNode[] => {
	const node = NODES.find((n) => n.id === id);
	return node ? [...pathTo(node.parent_id), node] : [];
};

function open(...nodes: FileNode[]) {
	const onMove = vi.fn();
	const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(
		<QueryClientProvider client={qc}>
			<MoveDialog
				open
				scope={{ projectId: "p" }}
				scopeName="Project"
				nodes={nodes}
				startFolderId={nodes[0].parent_id}
				pending={false}
				onMove={onMove}
				onClose={() => {}}
			/>
		</QueryClientProvider>,
	);
	return onMove;
}
const button = (name: string) => screen.findByRole("button", { name });
const absent = (name: string) =>
	expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();

describe("MoveDialog", () => {
	beforeEach(() => {
		get.mockImplementation(async (url: string, config) => {
			const path = url.match(/nodes\/(.+)\/path$/);
			const parent = config?.params?.parent_id ?? null;
			const items = path
				? pathTo(decodeURIComponent(path[1]))
				: NODES.filter((n) => n.parent_id === parent);
			return { data: { data: { items, total_count: items.length } } };
		});
	});

	it("offers a task's file the folders of its task only", async () => {
		const onMove = open(file("logo.png", "Designs"));

		await userEvent.click(await button("PACA-1"));
		await button("Notes");
		absent("Project");
		absent("Task attachments");
		absent("Reports");

		await userEvent.click(await button("Move here"));
		expect(onMove).toHaveBeenCalledWith("PACA-1");
	});

	it("does not offer the tasks' folders to a project file", async () => {
		const onMove = open(file("budget.xlsx", null));

		await userEvent.click(await button("Reports"));
		absent("Task attachments");
		await userEvent.click(await button("Move here"));
		expect(onMove).toHaveBeenCalledWith("Reports");

		await userEvent.click(await button("Project"));
		await button("Reports");
		absent("Task attachments");
	});

	it("does not move items of a task together with others", async () => {
		open(file("logo.png", "Designs"), file("budget.xlsx", null));

		await screen.findByText(/can only be moved inside that task/);
		await userEvent.click(await button("PACA-1"));
		expect(await button("Move here")).toBeDisabled();
	});

	it("moves items of one task together, wherever they are in it", async () => {
		const onMove = open(file("logo.png", "Designs"), file("a.txt", "PACA-1"));

		await userEvent.click(await button("PACA-1"));
		await userEvent.click(await button("Notes"));
		await userEvent.click(await button("Move here"));
		expect(onMove).toHaveBeenCalledWith("Notes");
	});
});
