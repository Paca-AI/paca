// Tests for conversations-layout.tsx's mobile master-detail branching (which
// of the list / detail (Outlet) panes show for each combination of
// isMobile, activeConversationId (from the URL params), and the `compose`
// search param — see conversations/index.tsx's validateSearch), plus a
// couple of light checks on the list item's name/rename-delete-menu
// rendering (deep click-through-the-menu-into-a-dialog interaction is left
// to manual browser verification — no other test in this codebase drives a
// Radix DropdownMenu through jsdom, and this component's own dialogs are
// simple, already-proven patterns copied from rename-view-dialog.tsx /
// interaction-layout.tsx's task-delete dialog).

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { AxiosError, type AxiosResponse } from "axios";
import type { ComponentProps, ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentConversation } from "@/lib/agent-api";

const { mockUseParams, mockUseSearch, mockUseIsMobile, conversationItemsRef } =
	vi.hoisted(() => ({
		mockUseParams: vi.fn(),
		mockUseSearch: vi.fn(),
		mockUseIsMobile: vi.fn(),
		conversationItemsRef: { current: [] as AgentConversation[] },
	}));

// ConversationsLayout reads conversationId/compose via useParams/useSearch
// and renders <Link>/<Outlet> — none of which resolve without a real
// RouterProvider ancestor. Mock all four so the component's own show/hide
// branching (what's under test here) can render standalone.
vi.mock("@tanstack/react-router", async () => {
	const actual = await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	);
	return {
		...actual,
		useParams: mockUseParams,
		useSearch: mockUseSearch,
		Link: ({
			children,
			to,
			params,
			...rest
		}: ComponentProps<"a"> & {
			to?: unknown;
			params?: Record<string, string>;
		}) => (
			<a
				href={
					typeof to === "string"
						? to.replace(/\$(\w+)/g, (_, name) => params?.[name] ?? "")
						: undefined
				}
				{...rest}
			>
				{children}
			</a>
		),
		Outlet: () => <div data-testid="outlet-pane" />,
	};
});

vi.mock("@/hooks/use-mobile", () => ({ useIsMobile: mockUseIsMobile }));

const mockGetTask = vi.hoisted(() => vi.fn());

vi.mock("@/lib/interaction-api", () => ({
	taskQueryOptions: (projectId: string, taskId: string) => ({
		queryKey: ["projects", projectId, "tasks", taskId],
		queryFn: () => mockGetTask(projectId, taskId),
		retry: false,
	}),
}));

vi.mock("@/lib/project-api", () => ({
	projectQueryOptions: (projectId: string) => ({
		queryKey: ["projects", projectId],
		queryFn: async () => ({ id: projectId, task_id_prefix: "WEB" }),
	}),
	taskStatusesQueryOptions: (projectId: string) => ({
		queryKey: ["projects", projectId, "task-statuses"],
		queryFn: async () => [
			{ id: "status-doing", name: "In Progress", color: "#f59e0b" },
		],
	}),
}));

vi.mock("@/lib/member-directory", () => ({
	useMemberDirectory: () => (id: string) =>
		id === "member-ana"
			? { id, username: "ana", full_name: "Ana Ruiz" }
			: undefined,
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

const mockListError = vi.hoisted(() => ({ current: null as Error | null }));

const mockUseIsNotProjectMember = vi.hoisted(() => vi.fn(() => false));

vi.mock("@/hooks/use-project-membership", () => ({
	useIsNotProjectMember: mockUseIsNotProjectMember,
}));

vi.mock("@/components/projects/project-membership-notice", () => ({
	ProjectMembershipNotice: () => <div role="note">membership notice</div>,
}));

vi.mock("@/hooks/use-project-realtime", () => ({
	useProjectRealtime: () => {},
}));

const mockGlobalRealtime = vi.hoisted(() => vi.fn());

vi.mock("@/hooks/use-global-agent-realtime", () => ({
	useGlobalAgentRealtime: mockGlobalRealtime,
}));

const mockListGlobal = vi.hoisted(() => vi.fn());

// agentsQueryOptions/conversationsQueryOptions call their fetchers from
// within the *same* module, so mocking just the fetcher export doesn't
// intercept that internal call — mock the *QueryOptions functions directly
// instead (same reasoning as agent-activity-tab.test.tsx).
vi.mock("@/lib/agent-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/agent-api")>("@/lib/agent-api");
	const page = () => ({
		items: conversationItemsRef.current,
		next_cursor: null,
	});
	return {
		...actual,
		agentsQueryOptions: () => ({
			queryKey: ["test", "agents"],
			queryFn: () => Promise.resolve([]),
		}),
		chattableAgentsQueryOptions: {
			queryKey: ["test", "chattable-agents"],
			queryFn: () => Promise.resolve([]),
		},
		conversationsQueryOptions: () => ({
			queryKey: ["test", "conversations"],
			queryFn: () =>
				mockListError.current
					? Promise.reject(mockListError.current)
					: Promise.resolve(page()),
			initialPageParam: undefined,
			getNextPageParam: () => undefined,
		}),
		globalConversationsQueryOptions: () => ({
			queryKey: ["test", "global-conversations"],
			queryFn: () => {
				mockListGlobal();
				return mockListError.current
					? Promise.reject(mockListError.current)
					: Promise.resolve(page());
			},
			initialPageParam: undefined,
			getNextPageParam: () => undefined,
		}),
	};
});

import { ConversationsLayout } from "./conversations-layout";

function wrapper({ children }: { children: ReactNode }) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

function setRoute({
	conversationId,
	compose = false,
}: {
	conversationId?: string;
	compose?: boolean;
}) {
	mockUseParams.mockReturnValue({ conversationId });
	mockUseSearch.mockReturnValue({ compose });
}

function fakeConversation(
	overrides: Partial<AgentConversation> = {},
): AgentConversation {
	return {
		id: "conv-1",
		agent_id: "agent-1",
		trigger_type: "chat_message",
		status: "finished",
		iteration_count: 0,
		input_tokens: 0,
		output_tokens: 0,
		total_tokens: 0,
		created_at: "2026-01-01T00:00:00Z",
		updated_at: "2026-01-01T00:00:00Z",
		...overrides,
	};
}

describe("ConversationsLayout", () => {
	beforeEach(() => {
		mockUseIsMobile.mockReturnValue(false);
		setRoute({});
		conversationItemsRef.current = [];
		mockListError.current = null;
		mockAccess.actions = ["*"];
		mockAccess.isLoading = false;
		mockGlobalRealtime.mockReset();
		mockListGlobal.mockReset();
		mockUseIsNotProjectMember.mockReturnValue(false);
		mockGetTask.mockReset();
		mockGetTask.mockResolvedValue({
			id: "task-9",
			task_number: 12,
			title: "Fix the login redirect",
			status_id: "status-doing",
			assignee_ids: ["member-ana", "member-gone"],
		});
	});

	it("tells a non-member on a phone about the membership, not a missing permission", async () => {
		const forbidden = new AxiosError("forbidden");
		forbidden.response = { status: 403 } as AxiosResponse;
		mockListError.current = forbidden;
		mockUseIsNotProjectMember.mockReturnValue(true);
		mockUseIsMobile.mockReturnValue(true);
		render(<ConversationsLayout projectId="p1" />, { wrapper });
		expect(await screen.findByRole("note")).toBeInTheDocument();
		expect(screen.queryByText(/permission to view/i)).not.toBeInTheDocument();
	});

	it("shows both the list and the detail pane on desktop", () => {
		setRoute({ conversationId: undefined, compose: false });
		render(<ConversationsLayout projectId="proj-1" />, { wrapper });
		expect(screen.getByText("Conversations")).toBeInTheDocument();
		expect(screen.getByTestId("outlet-pane")).toBeInTheDocument();
	});

	it("shows both panes on desktop even with an active conversation", () => {
		setRoute({ conversationId: "conv-1", compose: false });
		render(<ConversationsLayout projectId="proj-1" />, { wrapper });
		expect(screen.getByText("Conversations")).toBeInTheDocument();
		expect(screen.getByTestId("outlet-pane")).toBeInTheDocument();
	});

	it("shows only the list on mobile when landing fresh", () => {
		mockUseIsMobile.mockReturnValue(true);
		setRoute({ conversationId: undefined, compose: false });
		render(<ConversationsLayout projectId="proj-1" />, { wrapper });
		expect(screen.getByText("Conversations")).toBeInTheDocument();
		expect(screen.queryByTestId("outlet-pane")).not.toBeInTheDocument();
		expect(screen.queryByText("Back")).not.toBeInTheDocument();
	});

	it("shows only the detail pane, with a Back link, after New conversation sets ?compose=true", () => {
		mockUseIsMobile.mockReturnValue(true);
		setRoute({ conversationId: undefined, compose: true });
		render(<ConversationsLayout projectId="proj-1" />, { wrapper });
		expect(screen.queryByText("Conversations")).not.toBeInTheDocument();
		expect(screen.getByTestId("outlet-pane")).toBeInTheDocument();
		expect(screen.getByText("Back")).toBeInTheDocument();
	});

	it("shows only the detail pane, with a Back link, when viewing an actual conversation", () => {
		mockUseIsMobile.mockReturnValue(true);
		setRoute({ conversationId: "conv-1", compose: false });
		render(<ConversationsLayout projectId="proj-1" />, { wrapper });
		expect(screen.queryByText("Conversations")).not.toBeInTheDocument();
		expect(screen.getByTestId("outlet-pane")).toBeInTheDocument();
		expect(screen.getByText("Back")).toBeInTheDocument();
	});

	describe("global chat permissions", () => {
		const NO_PERMISSION = "You don't have permission to view conversations";
		const newConversation = () =>
			screen.queryByRole("button", { name: "New conversation" });

		it("replaces the page with the no-permission state without conversations:read", () => {
			mockAccess.actions = ["users:read"];
			render(<ConversationsLayout />, { wrapper });
			expect(screen.getByText(NO_PERMISSION)).toBeInTheDocument();
			expect(screen.getByText(/workspace administrator/)).toBeInTheDocument();
			expect(screen.queryByTestId("outlet-pane")).not.toBeInTheDocument();
			expect(newConversation()).not.toBeInTheDocument();
			expect(mockListGlobal).not.toHaveBeenCalled();
			expect(mockGlobalRealtime).toHaveBeenLastCalledWith(false);
		});

		it("treats conversations:write alone as no access", () => {
			mockAccess.actions = ["conversations:write"];
			render(<ConversationsLayout />, { wrapper });
			expect(screen.getByText(NO_PERMISSION)).toBeInTheDocument();
			expect(newConversation()).not.toBeInTheDocument();
		});

		it("does not flash the no-permission state while permissions load", () => {
			mockAccess.actions = [];
			mockAccess.isLoading = true;
			render(<ConversationsLayout />, { wrapper });
			expect(screen.queryByText(NO_PERMISSION)).not.toBeInTheDocument();
			expect(screen.getByText("Conversations")).toBeInTheDocument();
			expect(mockListGlobal).not.toHaveBeenCalled();
		});

		it("shows the list without any way to change it with conversations:read only", async () => {
			mockAccess.actions = ["conversations:read"];
			conversationItemsRef.current = [fakeConversation({ title: "My chat" })];
			render(<ConversationsLayout />, { wrapper });
			expect(
				await screen.findByRole("link", { name: "My chat" }),
			).toHaveAttribute("href", "/conversations/conv-1");
			expect(screen.getByTestId("outlet-pane")).toBeInTheDocument();
			expect(newConversation()).not.toBeInTheDocument();
			expect(
				screen.queryByRole("button", { name: "More actions" }),
			).not.toBeInTheDocument();
			expect(mockGlobalRealtime).toHaveBeenLastCalledWith(true);
		});

		it("offers starting and managing conversations with both actions", async () => {
			mockAccess.actions = ["conversations:read", "conversations:write"];
			conversationItemsRef.current = [fakeConversation({ title: "My chat" })];
			render(<ConversationsLayout />, { wrapper });
			expect(
				await screen.findByRole("button", { name: "More actions" }),
			).toBeInTheDocument();
			expect(newConversation()).toBeInTheDocument();
		});

		it("shows the no-permission state in the list when the API refuses it", async () => {
			const forbidden = new AxiosError("forbidden");
			forbidden.response = { status: 403 } as AxiosResponse;
			mockListError.current = forbidden;
			render(<ConversationsLayout />, { wrapper });
			expect(await screen.findByText(NO_PERMISSION)).toBeInTheDocument();
		});
	});

	describe("conversation naming", () => {
		it("shows a custom title in place of the agent name once one is set", async () => {
			conversationItemsRef.current = [
				fakeConversation({ title: "Fix the login bug" }),
			];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			expect(await screen.findByText("Fix the login bug")).toBeInTheDocument();
		});

		it("falls back to the agent id when there is no title and no matching agent (unchanged pre-naming behavior)", async () => {
			conversationItemsRef.current = [fakeConversation({ title: null })];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			expect(
				await screen.findByText("agent-1".slice(0, 8)),
			).toBeInTheDocument();
		});

		it("shows the rename/delete menu trigger when the caller can manage conversations", async () => {
			conversationItemsRef.current = [fakeConversation()];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			expect(
				await screen.findByRole("button", { name: "More actions" }),
			).toBeInTheDocument();
		});
	});

	describe("task link", () => {
		it("turns the trigger label into a link to the task", async () => {
			conversationItemsRef.current = [
				fakeConversation({
					trigger_type: "task_assigned",
					triggered_by_member_id: "member-1",
					task_id: "task-9",
				}),
			];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			const link = await screen.findByRole("link", { name: "Task" });
			expect(link).toHaveAttribute("href", "/projects/proj-1/tasks/task-9");
		});

		it("names the task in the link's tooltip, loading it only once the tooltip opens", async () => {
			conversationItemsRef.current = [
				fakeConversation({
					trigger_type: "task_assigned",
					triggered_by_member_id: "member-1",
					task_id: "task-9",
				}),
			];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			const link = await screen.findByRole("link", { name: "Task" });
			expect(mockGetTask).not.toHaveBeenCalled();

			fireEvent.focus(link);
			expect(
				await screen.findByText("Fix the login redirect"),
			).toBeInTheDocument();
			expect(screen.getByText("WEB-12")).toBeInTheDocument();
			expect(await screen.findByText("In Progress")).toBeInTheDocument();
			// A member the directory cannot resolve is left out.
			expect(screen.getByText("Ana Ruiz")).toBeInTheDocument();
			expect(mockGetTask).toHaveBeenCalledWith("proj-1", "task-9");
		});

		it("says so in the tooltip when the task has no assignee", async () => {
			mockGetTask.mockResolvedValue({
				id: "task-9",
				task_number: 12,
				title: "Fix the login redirect",
				assignee_ids: [],
			});
			conversationItemsRef.current = [
				fakeConversation({
					trigger_type: "task_assigned",
					triggered_by_member_id: "member-1",
					task_id: "task-9",
				}),
			];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			fireEvent.focus(await screen.findByRole("link", { name: "Task" }));
			expect(await screen.findByText("Unassigned")).toBeInTheDocument();
		});

		it("shows the status alone when none of the task's assignees can be resolved", async () => {
			mockGetTask.mockResolvedValue({
				id: "task-9",
				task_number: 12,
				title: "Fix the login redirect",
				status_id: "status-doing",
				assignee_ids: ["member-gone"],
			});
			conversationItemsRef.current = [
				fakeConversation({
					trigger_type: "task_assigned",
					triggered_by_member_id: "member-1",
					task_id: "task-9",
				}),
			];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			fireEvent.focus(await screen.findByRole("link", { name: "Task" }));
			const status = await screen.findByText("In Progress");
			expect(status.parentElement).toHaveTextContent(/^In Progress$/);
			expect(screen.queryByText("Unassigned")).not.toBeInTheDocument();
		});

		it("falls back to a generic tooltip when the task cannot be read", async () => {
			mockGetTask.mockRejectedValueOnce(new Error("forbidden"));
			conversationItemsRef.current = [
				fakeConversation({
					trigger_type: "task_assigned",
					triggered_by_member_id: "member-1",
					task_id: "task-9",
				}),
			];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			fireEvent.focus(await screen.findByRole("link", { name: "Task" }));
			expect(await screen.findByText("Open task")).toBeInTheDocument();
		});

		it("keeps the trigger label as plain text for a conversation without a task", async () => {
			conversationItemsRef.current = [
				fakeConversation({ title: "Plain chat" }),
			];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			await screen.findByText("Plain chat");
			expect(screen.getByText("Chat")).not.toHaveAttribute("href");
			expect(screen.queryByTitle("Open task")).not.toBeInTheDocument();
		});

		it("keeps the conversation and the task as separate links, not nested", async () => {
			conversationItemsRef.current = [
				fakeConversation({
					title: "Fix the login bug",
					trigger_type: "task_assigned",
					triggered_by_member_id: "member-1",
					task_id: "task-9",
				}),
			];
			render(<ConversationsLayout projectId="proj-1" />, { wrapper });
			const conversation = await screen.findByRole("link", {
				name: "Fix the login bug",
			});
			expect(conversation).toHaveAttribute(
				"href",
				"/projects/proj-1/conversations/conv-1",
			);
			expect(conversation.querySelector("a")).toBeNull();
			expect(
				screen.getByRole("link", { name: "Task" }).closest("a a"),
			).toBeNull();
		});
	});
});
