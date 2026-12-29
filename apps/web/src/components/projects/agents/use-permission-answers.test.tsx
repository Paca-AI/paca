import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	canWrite: true,
	notMember: false,
	post: vi.fn(),
}));
vi.mock("@/hooks/use-conversation-access", () => ({
	useConversationAccess: () => ({ canWrite: mocks.canWrite }),
}));
vi.mock("@/hooks/use-project-membership", () => ({
	useIsNotProjectMember: () => mocks.notMember,
}));
vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { post: mocks.post } },
	onTokenRefreshed: () => () => {},
}));

import { usePermissionAnswers } from "./use-permission-answers";

const render = (projectId: string | undefined, conversationId: string | null) =>
	renderHook(() => usePermissionAnswers(projectId, conversationId), {
		wrapper: ({ children }: { children: ReactNode }) => (
			<QueryClientProvider client={new QueryClient()}>
				{children}
			</QueryClientProvider>
		),
	}).result;

describe("usePermissionAnswers", () => {
	beforeEach(() => {
		mocks.canWrite = true;
		mocks.notMember = false;
		mocks.post.mockReset().mockResolvedValue({});
	});

	it.each([
		["a project", "p1", "/projects/p1/conversations/c1"],
		["global chat", undefined, "/agents/conversations/c1"],
	])("answers in %s", async (_, projectId, conversation) => {
		const result = render(projectId, "c1");
		expect(result.current.canAnswer).toBe(true);
		await act(() => result.current.answer("r/1", "yes"));
		expect(mocks.post).toHaveBeenCalledExactlyOnceWith(
			`${conversation}/permission-requests/r%2F1/answer`,
			{ option_id: "yes" },
		);
	});

	it("is for members who may write, once there is a conversation", () => {
		expect(render("p1", null).current.canAnswer).toBe(false);
		mocks.notMember = true;
		expect(render("p1", "c1").current.canAnswer).toBe(false);
		mocks.notMember = false;
		mocks.canWrite = false;
		expect(render("p1", "c1").current.canAnswer).toBe(false);
	});
});
