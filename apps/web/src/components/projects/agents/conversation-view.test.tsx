// Tests for ConversationView's refusal states and the task link in its header.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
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
		useParams: () => ({}),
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

// The caller's effective actions, in the project or workspace-wide alike.
const mockAccess = vi.hoisted(() => ({
	actions: ["*"] as string[],
	isLoading: false,
}));

vi.mock("@/hooks/use-effective-actions", async () => {
	const { hasAction } = await vi.importActual<
		typeof import("@/lib/policy/actions")
	>("@/lib/policy/actions");
	return {
		useEffectiveActions: () => ({
			has: (action: string) => hasAction(mockAccess.actions, action),
			isLoading: mockAccess.isLoading,
		}),
	};
});

vi.mock("@/lib/agent-directory", () => ({
	useAgentDirectory: () => () => undefined,
}));

const mockEvents = vi.hoisted(() => ({ current: [] as unknown[] }));

vi.mock("./use-conversation-event-window", () => ({
	useConversationEventWindow: () => ({
		events: mockEvents.current,
		isLoading: false,
		setFollowing: () => {},
	}),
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
		globalConversationQueryOptions: () => ({
			queryKey: ["test", "global-conversation"],
			queryFn: () => mockGetGlobalConversation(),
		}),
		heartbeatGlobalConversation: () => Promise.resolve(),
		answerPermissionRequest: mockAnswer,
	};
});

const mockGetGlobalConversation = vi.hoisted(() => vi.fn());
const mockAnswer = vi.hoisted(() => vi.fn());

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

describe("ConversationView in global chat", () => {
	const composer = () =>
		screen.queryByRole("textbox", { name: "Message input" });
	const stop = () => screen.queryByRole("button", { name: "Stop" });

	beforeEach(() => {
		mockUseIsNotProjectMember.mockReturnValue(false);
		mockAccess.actions = ["*"];
		mockAccess.isLoading = false;
		mockGetGlobalConversation.mockReset().mockResolvedValue({
			id: "c1",
			agent_id: "agent-1",
			chat_session_id: "session-1",
			trigger_type: "chat_message",
			status: "paused",
		});
	});

	it("offers the composer and controls with conversations:write", async () => {
		mockAccess.actions = ["conversations:read", "conversations:write"];
		render(<ConversationView conversationId="c1" />, { wrapper });
		expect(await screen.findByText("Chat session")).toBeInTheDocument();
		expect(composer()).toBeInTheDocument();
		expect(stop()).toBeInTheDocument();
	});

	it("is read-only with conversations:read alone", async () => {
		mockAccess.actions = ["conversations:read"];
		render(<ConversationView conversationId="c1" />, { wrapper });
		expect(await screen.findByText("Chat session")).toBeInTheDocument();
		expect(composer()).not.toBeInTheDocument();
		expect(stop()).not.toBeInTheDocument();
	});

	it("lets the caller answer a permission request, unless they may only read", async () => {
		mockGetGlobalConversation.mockResolvedValue({
			id: "c1",
			agent_id: "agent-1",
			chat_session_id: "session-1",
			trigger_type: "chat_message",
			status: "running",
		});
		mockEvents.current = [
			{
				id: "e1",
				conversation_id: "c1",
				event_index: 0,
				event_type: "permission_request",
				event_source: "agent",
				created_at: "2026-01-01T00:00:00.000Z",
				payload: {
					requestId: "r1",
					toolCall: { toolCallId: "tc-1", title: "rm -rf build" },
					options: [{ optionId: "yes", name: "Allow once" }],
				},
			},
		];
		mockAnswer.mockResolvedValue(undefined);
		try {
			const { unmount } = render(<ConversationView conversationId="c1" />, {
				wrapper,
			});
			fireEvent.click(
				await screen.findByRole("button", { name: "Allow once" }),
			);
			await waitFor(() =>
				expect(mockAnswer).toHaveBeenCalledExactlyOnceWith(
					undefined,
					"c1",
					"r1",
					"yes",
				),
			);
			unmount();

			mockAccess.actions = ["conversations:read"];
			render(<ConversationView conversationId="c1" />, { wrapper });
			expect(
				await screen.findByRole("region", {
					name: "Permission needed: rm -rf build",
				}),
			).toBeInTheDocument();
			expect(
				screen.queryByRole("button", { name: "Allow once" }),
			).not.toBeInTheDocument();
		} finally {
			mockEvents.current = [];
		}
	});

	it("keeps the loading state until the permissions are known", async () => {
		mockAccess.actions = [];
		mockAccess.isLoading = true;
		render(<ConversationView conversationId="c1" />, { wrapper });
		await waitFor(() => expect(mockGetGlobalConversation).toHaveBeenCalled());
		await new Promise((resolve) => setTimeout(resolve, 0));
		expect(screen.queryByText("Chat session")).not.toBeInTheDocument();
		expect(screen.queryByText(/permission to view/i)).not.toBeInTheDocument();
	});

	it("says an unknown conversation was not found", async () => {
		const error = new AxiosError("not found");
		error.response = { status: 404 } as AxiosResponse;
		mockGetGlobalConversation.mockRejectedValue(error);
		render(<ConversationView conversationId="c1" />, { wrapper });
		expect(
			await screen.findByText("Conversation not found"),
		).toBeInTheDocument();
		expect(screen.queryByText(/permission to view/i)).not.toBeInTheDocument();
	});

	it("points a refused caller to a workspace administrator", async () => {
		mockAccess.actions = [];
		const error = new AxiosError("forbidden");
		error.response = { status: 403 } as AxiosResponse;
		mockGetGlobalConversation.mockRejectedValue(error);
		render(<ConversationView conversationId="c1" />, { wrapper });
		expect(await screen.findByText(/permission to view/i)).toBeInTheDocument();
		expect(screen.getByText(/workspace administrator/)).toBeInTheDocument();
	});
});
