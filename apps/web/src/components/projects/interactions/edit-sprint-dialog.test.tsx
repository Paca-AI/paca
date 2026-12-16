import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Sprint } from "@/lib/interaction-api";
import { EditSprintDialog } from "./edit-sprint-dialog";
import { ListGroup } from "./list-group";

const api = vi.hoisted(() => ({
	get: vi.fn(),
	post: vi.fn(),
	patch: vi.fn(),
	delete: vi.fn(),
}));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: api } }));

const sprint: Sprint = {
	id: "s1",
	project_id: "p1",
	name: "Sprint 5",
	goal: null,
	start_date: null,
	end_date: null,
	status: "planned",
	created_at: "2026-01-01T00:00:00Z",
	updated_at: "2026-01-01T00:00:00Z",
};

function withClient(ui: React.ReactNode) {
	const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

beforeEach(() => {
	for (const call of Object.values(api)) call.mockReset();
});

describe("EditSprintDialog", () => {
	function Harness({ onDeleted }: { onDeleted?: () => void }) {
		const [open, setOpen] = useState(true);
		return (
			<EditSprintDialog
				projectId="p1"
				sprint={sprint}
				open={open}
				onOpenChange={setOpen}
				onDeleted={onDeleted}
			/>
		);
	}

	it("saves a new name and closes", async () => {
		api.patch.mockResolvedValue({ data: { data: { ...sprint, name: "MVP" } } });
		withClient(<Harness />);

		fireEvent.change(screen.getByLabelText("Name"), {
			target: { value: "MVP" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

		await waitFor(() =>
			expect(api.patch).toHaveBeenCalledWith("/projects/p1/sprints/s1", {
				name: "MVP",
				goal: null,
				start_date: null,
				end_date: null,
			}),
		);
		await waitFor(() => expect(screen.queryByLabelText("Name")).toBeNull());
	});

	it("stays open with an error when saving fails", async () => {
		api.patch.mockRejectedValue(new Error("boom"));
		withClient(<Harness />);

		fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

		expect(
			await screen.findByText("Failed to update sprint. Please try again."),
		).toBeInTheDocument();
		expect(screen.getByLabelText("Name")).toBeInTheDocument();
	});

	it("deletes only after the confirmation, then reports it", async () => {
		api.delete.mockResolvedValue({});
		const onDeleted = vi.fn();
		withClient(<Harness onDeleted={onDeleted} />);

		fireEvent.click(screen.getByRole("button", { name: "Delete sprint" }));
		expect(api.delete).not.toHaveBeenCalled();

		fireEvent.click(
			await screen.findByRole("button", { name: "Delete sprint" }),
		);

		await waitFor(() =>
			expect(api.delete).toHaveBeenCalledWith("/projects/p1/sprints/s1"),
		);
		await waitFor(() => expect(onDeleted).toHaveBeenCalledOnce());
		expect(screen.queryByLabelText("Name")).toBeNull();
	});
});

describe("ListGroup sprint header", () => {
	function renderGroup(
		props: Partial<React.ComponentProps<typeof ListGroup>> = {},
	) {
		const onCollapseChange = vi.fn();
		withClient(
			<ListGroup
				groupDef={{ key: "s1", label: "Sprint 5", fieldValue: "s1" }}
				tasks={[]}
				statuses={[]}
				taskTypes={[]}
				members={[]}
				customFields={[]}
				canCreate={false}
				swimlaneDefs={[]}
				swimlaneBy={undefined}
				onCreateTask={vi.fn()}
				onTaskClick={vi.fn()}
				isStatusGrouping={false}
				visibleFields={[]}
				columnBy="sprint"
				projectId="p1"
				sprint={sprint}
				onCollapseChange={onCollapseChange}
				{...props}
			/>,
		);
		return { onCollapseChange };
	}

	it("opens the edit dialog from the pencil without collapsing the group", () => {
		const { onCollapseChange } = renderGroup({ canEditSprint: true });

		const edit = screen.getByRole("button", { name: "Edit sprint" });
		fireEvent.click(edit);

		expect(screen.getByLabelText("Name")).toHaveValue("Sprint 5");
		expect(onCollapseChange).not.toHaveBeenCalled();
	});

	it("keeps Enter on the pencil from toggling the group", () => {
		const { onCollapseChange } = renderGroup({ canEditSprint: true });

		fireEvent.keyDown(screen.getByRole("button", { name: "Edit sprint" }), {
			key: "Enter",
		});

		expect(onCollapseChange).not.toHaveBeenCalled();
	});

	it("offers no pencil without permission to manage sprints", () => {
		renderGroup();
		expect(screen.queryByRole("button", { name: "Edit sprint" })).toBeNull();
	});

	it("offers no pencil on a group that is not a sprint", () => {
		renderGroup({ sprint: undefined, canEditSprint: true });
		expect(screen.queryByRole("button", { name: "Edit sprint" })).toBeNull();
	});
});
