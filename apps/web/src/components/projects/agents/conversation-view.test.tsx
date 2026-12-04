// Tests for the task link in a conversation's header (ConversationTaskLink).

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import type { ComponentProps, ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockGetTask } = vi.hoisted(() => ({ mockGetTask: vi.fn() }));

vi.mock("@tanstack/react-router", async () => {
	const actual = await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	);
	return {
		...actual,
		Link: ({
			children,
			to,
			params,
			...rest
		}: ComponentProps<"a"> & {
			to: string;
			params?: Record<string, string>;
		}) => (
			<a
				href={to.replace(/\$(\w+)/g, (_, name) => params?.[name] ?? "")}
				{...rest}
			>
				{children}
			</a>
		),
	};
});

// taskQueryOptions calls getTask from inside its own module, so mocking the
// getTask export wouldn't reach it; replace the query options instead.
vi.mock("@/lib/interaction-api", async () => {
	const actual = await vi.importActual<typeof import("@/lib/interaction-api")>(
		"@/lib/interaction-api",
	);
	return {
		...actual,
		taskQueryOptions: (projectId: string, taskId: string) => ({
			queryKey: ["test", "task", projectId, taskId],
			queryFn: () => mockGetTask(projectId, taskId),
		}),
	};
});

import { ConversationTaskLink } from "./conversation-view";

function wrapper({ children }: { children: ReactNode }) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

describe("ConversationTaskLink", () => {
	beforeEach(() => {
		mockGetTask.mockReset();
	});

	it("links to the task and shows its title once loaded", async () => {
		mockGetTask.mockResolvedValue({ id: "task-9", title: "Fix the login bug" });
		render(<ConversationTaskLink projectId="proj-1" taskId="task-9" />, {
			wrapper,
		});
		expect(
			await screen.findByRole("link", { name: "Fix the login bug" }),
		).toHaveAttribute("href", "/projects/proj-1/tasks/task-9");
	});

	it("links to the task under a generic label while the title loads", () => {
		mockGetTask.mockReturnValue(new Promise(() => {}));
		render(<ConversationTaskLink projectId="proj-1" taskId="task-9" />, {
			wrapper,
		});
		expect(screen.getByRole("link", { name: "Task" })).toHaveAttribute(
			"href",
			"/projects/proj-1/tasks/task-9",
		);
	});

	it("shows no link for a task that can't be read", async () => {
		mockGetTask.mockRejectedValue(new Error("not found"));
		render(<ConversationTaskLink projectId="proj-1" taskId="task-9" />, {
			wrapper,
		});
		await waitFor(() =>
			expect(screen.queryByRole("link")).not.toBeInTheDocument(),
		);
	});
});
