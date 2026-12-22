// Tests for ConversationView's refusal states and the task link in its header.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { AxiosError, type AxiosResponse } from "axios";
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

const mockUseIsNotProjectMember = vi.hoisted(() => vi.fn(() => false));

vi.mock("@/hooks/use-project-membership", () => ({
	useIsNotProjectMember: mockUseIsNotProjectMember,
}));

vi.mock("@/components/projects/project-membership-notice", () => ({
	ProjectMembershipNotice: () => <div role="note">membership notice</div>,
}));

vi.mock("@/hooks/use-project-permissions", () => ({
	useProjectPermissions: () => ({ hasProjectPermission: () => true }),
}));

vi.mock("@/lib/agent-directory", () => ({
	useAgentDirectory: () => () => undefined,
}));

vi.mock("./use-conversation-event-window", () => ({
	useConversationEventWindow: () => ({ events: [], isLoading: false }),
}));

vi.mock("@/lib/agent-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/agent-api")>("@/lib/agent-api");
	return {
		...actual,
		conversationQueryOptions: () => ({
			queryKey: ["test", "conversation"],
			queryFn: () => {
				const error = new AxiosError("forbidden");
				error.response = { status: 403 } as AxiosResponse;
				return Promise.reject(error);
			},
		}),
	};
});

import { ConversationTaskLink, ConversationView } from "./conversation-view";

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

describe("ConversationView on a 403", () => {
	it("tells a non-member about the membership, not a missing permission", async () => {
		mockUseIsNotProjectMember.mockReturnValue(true);
		render(<ConversationView projectId="p1" conversationId="c1" />, {
			wrapper,
		});
		expect(await screen.findByRole("note")).toBeInTheDocument();
		expect(screen.queryByText(/permission to view/i)).not.toBeInTheDocument();
	});

	it("tells a member they lack permission", async () => {
		mockUseIsNotProjectMember.mockReturnValue(false);
		render(<ConversationView projectId="p1" conversationId="c1" />, {
			wrapper,
		});
		expect(await screen.findByText(/permission to view/i)).toBeInTheDocument();
		expect(screen.queryByRole("note")).not.toBeInTheDocument();
	});
});
