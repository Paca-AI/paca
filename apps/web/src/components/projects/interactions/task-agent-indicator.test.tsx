import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentConversation } from "@/lib/agent-api";
import { TaskAgentChip, TaskAgentIndicator } from "./task-agent-indicator";

const mockGet = vi.hoisted(() => vi.fn());

// The chip links to the conversation; a plain anchor stands in for the
// router's Link so the test needs no router.
vi.mock("@tanstack/react-router", () => ({
	Link: ({
		params,
		children,
		to: _to,
		...rest
	}: {
		params: { projectId: string; conversationId: string };
		children: ReactNode;
		to: string;
	}) => (
		<a
			href={`/projects/${params.projectId}/conversations/${params.conversationId}`}
			{...rest}
		>
			{children}
		</a>
	),
}));

vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get: mockGet } },
}));

/** Answers the conversation list with `conversations` (or fails it), the
 *  agent lookup with `agents`, and the caller's permissions with `actions`. */
function serve(
	conversations: AgentConversation[] | Error,
	agents: { id: string; name: string }[] = [],
	actions: string[] = ["conversations:read"],
) {
	mockGet.mockImplementation(async (url: string) => {
		if (url.endsWith("/members/me/permissions")) {
			return { data: { data: { actions } } };
		}
		if (url.endsWith("/conversations")) {
			if (conversations instanceof Error) throw conversations;
			return { data: { data: page(conversations) } };
		}
		return { data: { data: { items: agents, next_cursor: null } } };
	});
}

const conversationCalls = () =>
	mockGet.mock.calls.filter(([url]) => String(url).endsWith("/conversations"));

const permissionCalls = () =>
	mockGet.mock.calls.filter(([url]) =>
		String(url).endsWith("/members/me/permissions"),
	);

function wrapper({ children }: { children: ReactNode }) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

const conversation = (
	id: string,
	taskId: string | null,
	agentId = "agent-1",
	status: AgentConversation["status"] = "running",
): AgentConversation => ({
	id,
	agent_id: agentId,
	project_id: "proj-1",
	trigger_type: "task_assigned",
	task_id: taskId,
	status,
	iteration_count: 0,
	input_tokens: 0,
	output_tokens: 0,
	total_tokens: 0,
	created_at: "2026-12-09T10:00:00Z",
	updated_at: "2026-12-09T10:00:00Z",
});

const page = (items: AgentConversation[]) => ({
	items,
	page_size: 200,
	next_cursor: null,
});

describe("TaskAgentIndicator", () => {
	beforeEach(() => {
		mockGet.mockReset();
	});

	it("asks only for the project's queued and running conversations", async () => {
		serve([conversation("c1", "task-1")]);
		render(<TaskAgentIndicator projectId="proj-1" taskId="task-1" />, {
			wrapper,
		});
		await screen.findByRole("img");
		expect(conversationCalls()).toEqual([
			[
				"/projects/proj-1/conversations",
				{ params: { status: "queued,running", page_size: 200 } },
			],
		]);
	});

	it("shows the blinking bot on a task with a running conversation", async () => {
		serve([conversation("c1", "task-1")]);
		render(<TaskAgentIndicator projectId="proj-1" taskId="task-1" />, {
			wrapper,
		});
		const bot = await screen.findByRole("img", {
			name: "An agent is working on this task",
		});
		expect(bot.querySelector(".agent-working-blink")).not.toBeNull();
	});

	it("names the agent, in its label and in the tooltip on hover", async () => {
		serve(
			[conversation("c1", "task-1", "agent-named")],
			[{ id: "agent-named", name: "Dev" }],
		);
		render(<TaskAgentIndicator projectId="proj-named" taskId="task-1" />, {
			wrapper,
		});
		const bot = await screen.findByRole("img", {
			name: "Dev is working on this task",
		});
		fireEvent.mouseEnter(bot);
		fireEvent.mouseMove(bot);
		expect(
			await screen.findByText("Dev is working on this task"),
		).toBeDefined();
	});

	it("shows a grey, still bot on a task whose conversation is queued", async () => {
		serve([conversation("c1", "task-1", "agent-1", "queued")]);
		render(<TaskAgentIndicator projectId="proj-1" taskId="task-1" />, {
			wrapper,
		});
		const bot = await screen.findByRole("img", {
			name: "An agent has this task in its queue",
		});
		expect(bot.className).toContain("text-muted-foreground");
		expect(bot.querySelector(".agent-working-blink")).toBeNull();
	});

	it("shows the running one when the task has a queued conversation too", async () => {
		serve([
			conversation("c1", "task-1", "agent-1", "queued"),
			conversation("c2", "task-1", "agent-2", "running"),
		]);
		render(<TaskAgentIndicator projectId="proj-1" taskId="task-1" />, {
			wrapper,
		});
		const bot = await screen.findByRole("img", {
			name: "An agent is working on this task",
		});
		expect(bot.querySelector(".agent-working-blink")).not.toBeNull();
	});

	it("shows nothing on a task no active conversation was started for", async () => {
		serve([conversation("c1", "task-2"), conversation("c2", null)]);
		const { container } = render(
			<TaskAgentIndicator projectId="proj-1" taskId="task-1" />,
			{ wrapper },
		);
		await vi.waitFor(() => expect(conversationCalls()).toHaveLength(1));
		await new Promise((resolve) => setTimeout(resolve, 0));
		expect(container.firstChild).toBeNull();
	});

	it("shows nothing when the conversations cannot be read", async () => {
		serve(new Error("forbidden"));
		const { container } = render(
			<TaskAgentIndicator projectId="proj-1" taskId="task-1" />,
			{ wrapper },
		);
		await vi.waitFor(() => expect(conversationCalls()).toHaveLength(1));
		await new Promise((resolve) => setTimeout(resolve, 0));
		expect(container.firstChild).toBeNull();
	});

	it("does not ask for the conversations of a user who may not read them", async () => {
		serve([conversation("c1", "task-1")], [], ["tasks:read"]);
		const { container } = render(
			<TaskAgentIndicator projectId="proj-1" taskId="task-1" />,
			{ wrapper },
		);
		await vi.waitFor(() => expect(permissionCalls()).toHaveLength(1));
		await new Promise((resolve) => setTimeout(resolve, 0));
		expect(conversationCalls()).toHaveLength(0);
		expect(container.firstChild).toBeNull();
	});
});

describe("TaskAgentIndicator on a queued conversation", () => {
	beforeEach(() => {
		mockGet.mockReset();
		vi.useFakeTimers({ shouldAdvanceTime: true });
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it("reads the list again and blinks once the conversation is running", async () => {
		serve([conversation("c1", "task-1", "agent-1", "queued")]);
		render(<TaskAgentIndicator projectId="proj-1" taskId="task-1" />, {
			wrapper,
		});
		await screen.findByRole("img", {
			name: "An agent has this task in its queue",
		});

		serve([conversation("c1", "task-1", "agent-1", "running")]);
		await vi.advanceTimersByTimeAsync(15_000);

		const bot = await screen.findByRole("img", {
			name: "An agent is working on this task",
		});
		expect(bot.querySelector(".agent-working-blink")).not.toBeNull();
		expect(conversationCalls()).toHaveLength(2);
	});

	it("stops reading the list again once nothing is queued", async () => {
		serve([conversation("c1", "task-1", "agent-1", "queued")]);
		render(<TaskAgentIndicator projectId="proj-1" taskId="task-1" />, {
			wrapper,
		});
		await screen.findByRole("img", {
			name: "An agent has this task in its queue",
		});

		serve([conversation("c1", "task-1", "agent-1", "running")]);
		await vi.advanceTimersByTimeAsync(15_000);
		await screen.findByRole("img", {
			name: "An agent is working on this task",
		});
		await vi.advanceTimersByTimeAsync(60_000);

		expect(conversationCalls()).toHaveLength(2);
	});
});

describe("TaskAgentIndicator limited to some agents", () => {
	beforeEach(() => {
		mockGet.mockReset();
	});

	it("shows the bot when the agent at work is one of them", async () => {
		serve([conversation("c1", "task-1", "agent-1")]);
		render(
			<TaskAgentIndicator
				projectId="proj-1"
				taskId="task-1"
				agentIds={["agent-1"]}
			/>,
			{ wrapper },
		);
		expect(await screen.findByRole("img")).toBeDefined();
	});

	it("shows one of them queued while another agent is running", async () => {
		serve([
			conversation("c1", "task-1", "agent-1", "queued"),
			conversation("c2", "task-1", "agent-2", "running"),
		]);
		render(
			<TaskAgentIndicator
				projectId="proj-1"
				taskId="task-1"
				agentIds={["agent-1"]}
			/>,
			{ wrapper },
		);
		expect(
			await screen.findByRole("img", {
				name: "An agent has this task in its queue",
			}),
		).toBeDefined();
	});

	it("shows nothing when it is another agent", async () => {
		serve([conversation("c1", "task-1", "agent-1")]);
		const { container } = render(
			<TaskAgentIndicator
				projectId="proj-1"
				taskId="task-1"
				agentIds={["agent-2"]}
			/>,
			{ wrapper },
		);
		await vi.waitFor(() => expect(conversationCalls()).toHaveLength(1));
		await new Promise((resolve) => setTimeout(resolve, 0));
		expect(container.firstChild).toBeNull();
	});
});

describe("TaskAgentChip", () => {
	beforeEach(() => {
		mockGet.mockReset();
	});

	it("says an agent is working and links to its conversation", async () => {
		serve([conversation("c1", "task-1")]);
		render(<TaskAgentChip projectId="proj-1" taskId="task-1" />, { wrapper });
		const chip = await screen.findByRole("link", {
			name: "An agent is working on this task",
		});
		expect(chip.getAttribute("href")).toBe("/projects/proj-1/conversations/c1");
		expect(chip.getAttribute("title")).toBe("Watch session");
		expect(chip.querySelector(".agent-working-blink")).not.toBeNull();
	});

	it("says the task is queued, without the blink", async () => {
		serve([conversation("c1", "task-1", "agent-1", "queued")]);
		render(<TaskAgentChip projectId="proj-1" taskId="task-1" />, { wrapper });
		const chip = await screen.findByRole("link", {
			name: "An agent has this task in its queue",
		});
		expect(chip.querySelector(".agent-working-blink")).toBeNull();
	});

	it("shows nothing on a task with no active conversation", async () => {
		serve([conversation("c1", "task-2")]);
		const { container } = render(
			<TaskAgentChip projectId="proj-1" taskId="task-1" />,
			{ wrapper },
		);
		await vi.waitFor(() => expect(conversationCalls()).toHaveLength(1));
		await new Promise((resolve) => setTimeout(resolve, 0));
		expect(container.firstChild).toBeNull();
	});
});
