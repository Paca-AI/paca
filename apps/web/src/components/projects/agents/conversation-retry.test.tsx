// Tests for retrying an interrupted run: the Retry control in a
// conversation's header and the interrupt-reason label.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentConversation } from "@/lib/agent-api";

const { mockRetry, mockNavigate } = vi.hoisted(() => ({
	mockRetry: vi.fn(),
	mockNavigate: vi.fn(),
}));

vi.mock("@tanstack/react-router", async () => {
	const actual = await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	);
	return { ...actual, useNavigate: () => mockNavigate };
});

vi.mock("@/lib/agent-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/agent-api")>("@/lib/agent-api");
	return { ...actual, retryConversation: mockRetry };
});

import { ConversationControls } from "./conversation-view";
import { InterruptReasonLabel } from "./interrupt-reason-label";

function wrapper({ children }: { children: ReactNode }) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

function conversation(
	over: Partial<AgentConversation> = {},
): AgentConversation {
	return {
		id: "conv-1",
		agent_id: "agent-1",
		project_id: "proj-1",
		trigger_type: "task_assigned",
		status: "failed",
		interrupt_reason: "runner_shutdown",
		iteration_count: 0,
		input_tokens: 0,
		output_tokens: 0,
		total_tokens: 0,
		created_at: "2026-12-01T00:00:00Z",
		updated_at: "2026-12-01T00:00:00Z",
		...over,
	};
}

describe("ConversationControls retry", () => {
	beforeEach(() => {
		mockRetry.mockReset();
		mockNavigate.mockReset();
	});

	it("retries a failed task run and opens the new conversation", async () => {
		mockRetry.mockResolvedValue(
			conversation({ id: "conv-2", status: "queued" }),
		);
		render(
			<ConversationControls
				projectId="proj-1"
				conversation={conversation()}
				isACP={false}
				canControl
			/>,
			{ wrapper },
		);

		await userEvent.click(screen.getByRole("button", { name: "Retry" }));

		await waitFor(() =>
			expect(mockNavigate).toHaveBeenCalledWith({
				to: "/projects/$projectId/conversations/$conversationId",
				params: { projectId: "proj-1", conversationId: "conv-2" },
			}),
		);
		expect(mockRetry).toHaveBeenCalledWith("proj-1", "conv-1");
	});

	it("offers no retry for a chat, which is continued by replying", () => {
		const { container } = render(
			<ConversationControls
				projectId="proj-1"
				conversation={conversation({ trigger_type: "chat_message" })}
				isACP={false}
				canControl
			/>,
			{ wrapper },
		);
		expect(container).toBeEmptyDOMElement();
	});

	it("offers no retry to a viewer who cannot control the conversation", () => {
		render(
			<ConversationControls
				projectId="proj-1"
				conversation={conversation()}
				isACP={false}
				canControl={false}
			/>,
			{ wrapper },
		);
		expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	});

	it("offers no retry for a run that finished", () => {
		render(
			<ConversationControls
				projectId="proj-1"
				conversation={conversation({
					status: "finished",
					interrupt_reason: null,
				})}
				isACP={false}
				canControl
			/>,
			{ wrapper },
		);
		expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	});
});

describe("InterruptReasonLabel", () => {
	it("names the reason and shows the error as its tooltip", () => {
		render(
			<InterruptReasonLabel
				reason="max_tool_calls"
				errorMessage="acp: exceeded max tool calls for this turn"
			/>,
		);
		const label = screen.getByTestId("interrupt-reason");
		expect(label).toHaveTextContent("Tool-call limit");
		expect(label).toHaveAttribute(
			"title",
			"acp: exceeded max tool calls for this turn",
		);
	});
});
