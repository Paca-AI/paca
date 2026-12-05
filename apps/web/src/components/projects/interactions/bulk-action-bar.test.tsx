import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ProjectMember, TaskStatus } from "@/lib/project-api";
import { useTaskSelectionStore } from "@/lib/task-selection-store";
import { BulkActionBar } from "./bulk-action-bar";

const statuses = [
	{ id: "s-todo", name: "Todo" },
	{ id: "s-done", name: "Done" },
] as unknown as TaskStatus[];

function select(...ids: string[]) {
	const store = useTaskSelectionStore.getState();
	store.setEnabled(true);
	for (const id of ids) store.toggle(id);
}

beforeEach(() => useTaskSelectionStore.getState().setEnabled(false));
afterEach(cleanup);

describe("task selection store", () => {
	it("toggles ids and forgets everything when disabled", () => {
		select("a", "b");
		expect(useTaskSelectionStore.getState().count).toBe(2);
		useTaskSelectionStore.getState().toggle("a");
		expect(useTaskSelectionStore.getState().selected).toEqual({ b: true });
		expect(useTaskSelectionStore.getState().count).toBe(1);
		useTaskSelectionStore.getState().setEnabled(false);
		expect(useTaskSelectionStore.getState()).toMatchObject({
			enabled: false,
			count: 0,
			selected: {},
		});
	});
});

describe("BulkActionBar", () => {
	it("renders nothing while no row is ticked", () => {
		render(<BulkActionBar statuses={statuses} onUpdateTaskField={vi.fn()} />);
		expect(screen.queryByRole("toolbar")).toBeNull();
	});

	it("applies a status to every ticked task, then clears the selection", async () => {
		const onUpdate = vi.fn();
		select("t1", "t2", "t3");
		render(<BulkActionBar statuses={statuses} onUpdateTaskField={onUpdate} />);
		expect(screen.getByRole("toolbar").textContent).toContain("3 selected");

		await userEvent.selectOptions(
			screen.getByRole("combobox", { name: /set status/i }),
			"Done",
		);

		expect(onUpdate.mock.calls).toEqual([
			["t1", { status_id: "s-done" }],
			["t2", { status_id: "s-done" }],
			["t3", { status_id: "s-done" }],
		]);
		expect(useTaskSelectionStore.getState().count).toBe(0);
		expect(screen.queryByRole("toolbar")).toBeNull();
	});

	it("sets importance from the level picked and a due date as a calendar date", async () => {
		const onUpdate = vi.fn();
		select("t1");
		const { rerender } = render(
			<BulkActionBar statuses={statuses} onUpdateTaskField={onUpdate} />,
		);
		await userEvent.selectOptions(
			screen.getByRole("combobox", { name: /set importance/i }),
			"High",
		);
		expect(onUpdate).toHaveBeenLastCalledWith("t1", { importance: 75 });

		select("t2");
		rerender(
			<BulkActionBar statuses={statuses} onUpdateTaskField={onUpdate} />,
		);
		fireEvent.change(screen.getByLabelText(/due date/i), {
			target: { value: "2026-12-15" },
		});
		expect(onUpdate).toHaveBeenLastCalledWith("t2", {
			due_date: "2026-12-15T00:00:00Z",
		});

		select("t3");
		rerender(
			<BulkActionBar statuses={statuses} onUpdateTaskField={onUpdate} />,
		);
		await userEvent.click(
			screen.getByRole("button", { name: /clear due date/i }),
		);
		expect(onUpdate).toHaveBeenLastCalledWith("t3", { due_date: null });
	});

	it("clears the selection on Escape and with the close button, changing nothing", async () => {
		const onUpdate = vi.fn();
		select("t1");
		render(<BulkActionBar statuses={statuses} onUpdateTaskField={onUpdate} />);
		await userEvent.keyboard("{Escape}");
		expect(useTaskSelectionStore.getState().count).toBe(0);

		select("t2");
		await userEvent.click(
			await screen.findByRole("button", { name: /clear selection/i }),
		);
		expect(useTaskSelectionStore.getState().count).toBe(0);
		expect(onUpdate).not.toHaveBeenCalled();
	});

	it("assigns every ticked task to a person, or to nobody, and never offers agents", async () => {
		const onUpdate = vi.fn();
		const members = [
			{ id: "m-ana", full_name: "Ana", username: "ana" },
			{
				id: "m-bot",
				full_name: "Helper",
				username: "bot",
				member_type: "agent",
			},
			{ id: "m-gio", full_name: "", username: "gio", member_type: "human" },
		] as unknown as ProjectMember[];
		select("t1", "t2");
		const { rerender } = render(
			<BulkActionBar
				statuses={statuses}
				members={members}
				onUpdateTaskField={onUpdate}
			/>,
		);
		const assign = screen.getByRole("combobox", { name: /assign to/i });
		expect(
			Array.from(assign.querySelectorAll("option")).map((o) => o.textContent),
		).toEqual(["Assign to…", "Unassigned", "Ana", "gio"]);

		await userEvent.selectOptions(assign, "Ana");
		expect(onUpdate.mock.calls).toEqual([
			["t1", { assignee_ids: ["m-ana"] }],
			["t2", { assignee_ids: ["m-ana"] }],
		]);

		select("t3");
		rerender(
			<BulkActionBar
				statuses={statuses}
				members={members}
				onUpdateTaskField={onUpdate}
			/>,
		);
		await userEvent.selectOptions(
			screen.getByRole("combobox", { name: /assign to/i }),
			"Unassigned",
		);
		expect(onUpdate).toHaveBeenLastCalledWith("t3", { assignee_ids: [] });
	});
});
