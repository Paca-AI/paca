// Tests for who gets a composer on the blank "new conversation" page.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	useNavigate: () => vi.fn(),
	useParams: () => ({}),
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

const mockNotMember = vi.hoisted(() => ({ current: false }));

vi.mock("@/hooks/use-project-membership", () => ({
	useIsNotProjectMember: () => mockNotMember.current,
}));

vi.mock("@/components/projects/project-membership-notice", () => ({
	ProjectMembershipNotice: () => <div role="note">membership notice</div>,
}));

vi.mock("./agent-picker", async () => {
	const actual =
		await vi.importActual<typeof import("./agent-picker")>("./agent-picker");
	const picker = () => ({ agentId: "agent-1", pickerState: null });
	return {
		...actual,
		useAgentPicker: picker,
		useGlobalAgentPicker: picker,
		useEnvironmentPicker: () => ({ pickerState: null }),
		AgentPickerInline: () => null,
		EnvironmentPickerInline: () => null,
		FolderPickerInline: () => null,
	};
});

import { NewConversationThread } from "./new-conversation-thread";

function wrapper({ children }: { children: ReactNode }) {
	return (
		<QueryClientProvider client={new QueryClient()}>
			{children}
		</QueryClientProvider>
	);
}

const composer = () => screen.queryByRole("textbox", { name: "Message input" });

beforeEach(() => {
	mockAccess.actions = [];
	mockAccess.isLoading = false;
	mockNotMember.current = false;
});

describe("NewConversationThread in global chat", () => {
	it.each([
		["neither action", []],
		["conversations:read only", ["conversations:read"]],
		["conversations:write only", ["conversations:write"]],
	])("has no composer with %s", (_name, actions) => {
		mockAccess.actions = actions;
		render(<NewConversationThread />, { wrapper });
		expect(composer()).not.toBeInTheDocument();
	});

	it("has a composer with both actions", () => {
		mockAccess.actions = ["conversations:read", "conversations:write"];
		render(<NewConversationThread />, { wrapper });
		expect(composer()).toBeInTheDocument();
	});
});

describe("NewConversationThread in a project", () => {
	it("needs only conversations:write", () => {
		mockAccess.actions = ["conversations:write"];
		render(<NewConversationThread projectId="p1" />, { wrapper });
		expect(composer()).toBeInTheDocument();
	});

	it("has no composer for a non-member", () => {
		mockAccess.actions = ["*"];
		mockNotMember.current = true;
		render(<NewConversationThread projectId="p1" />, { wrapper });
		expect(composer()).not.toBeInTheDocument();
		expect(screen.getByRole("note")).toBeInTheDocument();
	});
});
