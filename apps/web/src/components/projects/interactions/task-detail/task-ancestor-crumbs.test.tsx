import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { Breadcrumb, BreadcrumbList } from "@/components/ui/breadcrumb";
import type { Task } from "@/lib/interaction-api";
import { TaskAncestorCrumbs } from "./task-ancestor-crumbs";

const get = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get } } }));

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", () => ({
	useNavigate: () => navigate,
	Link: ({
		params,
		children,
		to: _to,
		...rest
	}: {
		params: { projectId: string; taskId: string };
		children: React.ReactNode;
		to: string;
	}) => (
		<a href={`/projects/${params.projectId}/tasks/${params.taskId}`} {...rest}>
			{children}
		</a>
	),
}));

const makeTask = (id: string, parent: string | null, title = id): Task => ({
	id,
	project_id: "p1",
	title,
	task_number: 1,
	parent_task_id: parent,
	importance: 0,
	custom_fields: {},
	created_at: "2026-01-01T00:00:00Z",
	updated_at: "2026-01-01T00:00:00Z",
	assignment_mode: "manual",
});

/** Serves GET /projects/p1/tasks/:id from the given tasks; anything else 404s. */
function serve(tasks: Task[]) {
	get.mockImplementation((url: string) => {
		const task = tasks.find((t) => url === `/projects/p1/tasks/${t.id}`);
		return task
			? Promise.resolve({ data: { data: task } })
			: Promise.reject(new Error("not found"));
	});
}

function renderCrumbs(task: Task) {
	const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	return render(
		<QueryClientProvider client={qc}>
			<Breadcrumb>
				<BreadcrumbList>
					<TaskAncestorCrumbs projectId="p1" task={task} />
				</BreadcrumbList>
			</Breadcrumb>
		</QueryClientProvider>,
	);
}

const linkTitles = () =>
	screen.getAllByRole("link").map((link) => link.textContent);

beforeEach(() => {
	get.mockReset();
	navigate.mockReset();
});

describe("TaskAncestorCrumbs", () => {
	it("renders nothing and fetches nothing for a task without a parent", () => {
		const { container } = renderCrumbs(makeTask("t1", null));
		expect(container.querySelectorAll("li")).toHaveLength(0);
		expect(get).not.toHaveBeenCalled();
	});

	it("links the Epic a task belongs to", async () => {
		serve([makeTask("epic", null, "Checkout")]);
		renderCrumbs(makeTask("t1", "epic"));

		const link = await screen.findByRole("link", { name: "Checkout" });
		expect(link).toHaveAttribute("href", "/projects/p1/tasks/epic");
	});

	it("lists every parent, topmost first", async () => {
		serve([
			makeTask("epic", null, "Checkout"),
			makeTask("story", "epic", "Pay by card"),
		]);
		renderCrumbs(makeTask("sub", "story"));

		await screen.findByRole("link", { name: "Checkout" });
		expect(linkTitles()).toEqual(["Checkout", "Pay by card"]);
	});

	it("folds the parents between the topmost and the direct one into a menu", async () => {
		serve([
			makeTask("a", null, "Epic A"),
			makeTask("b", "a", "Level B"),
			makeTask("c", "b", "Level C"),
			makeTask("d", "c", "Level D"),
		]);
		renderCrumbs(makeTask("t1", "d"));

		await screen.findByRole("link", { name: "Epic A" });
		expect(linkTitles()).toEqual(["Epic A", "Level D"]);

		await userEvent.click(
			screen.getByRole("button", { name: "More parent tasks" }),
		);
		await userEvent.click(await screen.findByText("Level C"));
		expect(navigate).toHaveBeenCalledWith({
			to: "/projects/$projectId/tasks/$taskId",
			params: { projectId: "p1", taskId: "c" },
		});
	});

	it("stops at a parent it cannot read", async () => {
		serve([makeTask("story", "gone", "Pay by card")]);
		renderCrumbs(makeTask("sub", "story"));

		await screen.findByRole("link", { name: "Pay by card" });
		await waitFor(() =>
			expect(get).toHaveBeenCalledWith("/projects/p1/tasks/gone"),
		);
		expect(linkTitles()).toEqual(["Pay by card"]);
	});

	it("stops when the parents loop back", async () => {
		serve([makeTask("a", "b", "Task A"), makeTask("b", "a", "Task B")]);
		renderCrumbs(makeTask("a", "b"));

		await screen.findByRole("link", { name: "Task B" });
		expect(linkTitles()).toEqual(["Task B"]);
		expect(get).toHaveBeenCalledTimes(1);
	});
});
