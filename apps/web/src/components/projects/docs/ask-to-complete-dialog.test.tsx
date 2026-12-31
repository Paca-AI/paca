import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import type { Document } from "@/lib/doc-api";

const m = vi.hoisted(() => ({
	createTask: vi.fn(),
	navigate: vi.fn(),
	toastAdd: vi.fn(),
}));
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => m.navigate }));
vi.mock("@/components/ui/toast", () => ({ toast: { add: m.toastAdd } }));
vi.mock("@/lib/interaction-api", () => ({ createTask: m.createTask }));
vi.mock("@/lib/member-directory", () => ({
	useMemberDirectory: () => () => ({ full_name: "Ann Lee", username: "ann" }),
}));
vi.mock("@/components/shared/member-select", () => ({
	MemberSelect: (p: {
		onChange: (id: string) => void;
		memberType?: string;
	}) => (
		<button type="button" onClick={() => p.onChange("m1")}>
			pick {p.memberType}
		</button>
	),
}));

import { AskToCompleteDialog } from "./ask-to-complete-dialog";

const onClose = vi.fn();
const open = () =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<AskToCompleteDialog
				projectId="p"
				doc={{ id: "d", title: "Release plan" } as Document}
				onClose={onClose}
			/>
		</QueryClientProvider>,
	);
const submit = () => screen.getByRole("button", { name: "Create task" });

beforeEach(() => vi.clearAllMocks());

it("creates a task for the person, linking to the document", async () => {
	m.createTask.mockResolvedValue({ id: "t1" });
	open();
	// Someone has to be chosen first. Only people are offered.
	expect((submit() as HTMLButtonElement).disabled).toBe(true);
	fireEvent.click(screen.getByText("pick human"));
	fireEvent.change(screen.getByLabelText("Message (optional)"), {
		target: { value: "Add the rollback steps\n\nand the owners" },
	});
	fireEvent.change(screen.getByLabelText("Due date (optional)"), {
		target: { value: "2027-01-15" },
	});
	fireEvent.click(submit());

	await waitFor(() => expect(onClose).toHaveBeenCalled());
	const [projectId, payload] = m.createTask.mock.calls[0];
	expect(projectId).toBe("p");
	expect(payload).toMatchObject({
		title: "Complete “Release plan”",
		assignee_ids: ["m1"],
		due_date: "2027-01-15T00:00:00Z",
	});
	const line = (text: string) => ({
		type: "paragraph",
		content: [{ type: "text", text, styles: {} }],
	});
	expect(payload.description).toEqual([
		line("Add the rollback steps"),
		line("and the owners"),
		{
			type: "paragraph",
			content: [
				{
					type: "link",
					href: `${window.location.origin}/projects/p/docs/d`,
					content: [{ type: "text", text: "Release plan", styles: {} }],
				},
			],
		},
	]);

	const { title, actionProps } = m.toastAdd.mock.calls[0][0];
	expect(title).toBe("Task created for Ann Lee");
	actionProps.onClick();
	expect(m.navigate).toHaveBeenCalledWith({
		to: "/projects/$projectId/tasks/$taskId",
		params: { projectId: "p", taskId: "t1" },
	});
});

it("stays open with what was typed when the task cannot be created", async () => {
	m.createTask.mockRejectedValue(new Error("no"));
	open();
	fireEvent.click(screen.getByText("pick human"));
	fireEvent.click(submit());
	await waitFor(() =>
		expect((submit() as HTMLButtonElement).disabled).toBe(false),
	);
	expect(m.createTask).toHaveBeenCalledTimes(1);
	expect(onClose).not.toHaveBeenCalled();
	expect(m.toastAdd).not.toHaveBeenCalled();
});
