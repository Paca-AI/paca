import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiErrorCode } from "@/lib/api-error";
import { renderWithQueries } from "@/test/render-with-queries";
import { AddMemberDialog } from "./add-member-dialog";

const projectApi = vi.hoisted(() => ({
	addProjectMember: vi.fn(),
}));

vi.mock("@/lib/project-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/project-api")>(
			"@/lib/project-api",
		);
	return { ...actual, addProjectMember: projectApi.addProjectMember };
});

vi.mock("@/lib/member-directory", () => ({
	invalidateMemberDirectory: vi.fn(),
}));

vi.mock("@/hooks/use-existing-member-ids", () => ({
	useExistingMemberIds: (_projectId: string, ids: string[]) => ({
		existingIds: new Set<string>(),
		resolvedIds: new Set(ids),
	}),
}));

vi.mock("@/lib/agent-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/agent-api")>("@/lib/agent-api");
	const { infiniteQueryOptions } = await vi.importActual<
		typeof import("@tanstack/react-query")
	>("@tanstack/react-query");
	return {
		...actual,
		chattableAgentsInfiniteQueryOptions: () =>
			infiniteQueryOptions({
				queryKey: ["test", "chattable-agents"],
				queryFn: async () => ({
					items: [
						{
							id: "agent-1",
							agent_scope: "global" as const,
							name: "Dev Bot",
							handle: "dev-bot",
							description: "",
							avatar_url: null,
							avatar_thumb_url: null,
							agent_type: "llm" as const,
							llm_provider: "anthropic",
							acp_provider: null,
							cli_provider: null,
						},
						{
							id: "agent-2",
							agent_scope: "global" as const,
							name: "Ops Bot",
							handle: "ops-bot",
							description: "",
							avatar_url: null,
							avatar_thumb_url: null,
							agent_type: "llm" as const,
							llm_provider: "anthropic",
							acp_provider: null,
							cli_provider: null,
						},
					],
					page_size: 30,
					next_cursor: null,
				}),
				initialPageParam: undefined as string | undefined,
				getNextPageParam: () => undefined,
			}),
	};
});

vi.mock("@/components/admin/global-roles/use-role-choices", () => ({
	useRoleChoices: () => ({
		roles: [],
		knownRoles: [],
		remote: {
			query: "",
			onQueryChange: () => {},
			hasMore: false,
			isLoadingMore: false,
			isError: false,
			onLoadMore: () => {},
		},
		status: undefined,
	}),
}));

vi.mock("@/components/admin/global-roles/role-option-list", () => ({
	RoleOptionList: ({ onChange }: { onChange: (ids: string[]) => void }) => (
		<button type="button" onClick={() => onChange(["role-1"])}>
			Assign role
		</button>
	),
}));

function renderDialog() {
	const onOpenChange = vi.fn();
	const view = renderWithQueries(
		<AddMemberDialog open onOpenChange={onOpenChange} projectId="project-1" />,
		{ permissions: ["users:read", "service_accounts:read"] },
	);
	return { ...view, onOpenChange };
}

async function selectAgentAndRole() {
	const user = userEvent.setup();
	await user.click(screen.getByRole("tab", { name: /AI Agent/i }));
	await user.click(await screen.findByRole("button", { name: /Dev Bot/ }));
	await user.click(screen.getByRole("button", { name: "Assign role" }));
	return user;
}

function errorWithCode(code: ApiErrorCode) {
	return {
		response: {
			status: 409,
			data: {
				success: false,
				error_code: code,
				error: "conflict",
			},
		},
	};
}

beforeEach(() => {
	projectApi.addProjectMember.mockReset();
});

describe("AddMemberDialog", () => {
	it("submits a selected global agent and closes the dialog", async () => {
		projectApi.addProjectMember.mockResolvedValue({ id: "member-1" });
		const { onOpenChange } = renderDialog();
		const user = await selectAgentAndRole();

		await user.click(screen.getByRole("button", { name: "Add member" }));

		await waitFor(() => {
			expect(projectApi.addProjectMember).toHaveBeenCalledWith("project-1", {
				agent_id: "agent-1",
				role_ids: ["role-1"],
			});
		});
		await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
	});

	it.each([
		[
			ApiErrorCode.ProjectAgentHandleConflict,
			/@dev-bot.*already exists in this project/i,
		],
		[ApiErrorCode.AgentProjectNotAllowed, /isn't allowed in this project/i],
		[ApiErrorCode.ProjectAgentNotInvitable, /Only global agents can be added/i],
	])("shows a specific message for %s and keeps the dialog open", async (code, expected) => {
		projectApi.addProjectMember.mockRejectedValue(errorWithCode(code));
		const { onOpenChange } = renderDialog();
		const user = await selectAgentAndRole();

		await user.click(screen.getByRole("button", { name: "Add member" }));

		await waitFor(() => {
			expect(screen.getByRole("alert")).toHaveTextContent(expected);
		});
		expect(screen.getByRole("dialog")).toBeInTheDocument();
		expect(screen.getByText("Dev Bot")).toBeInTheDocument();
		expect(onOpenChange).not.toHaveBeenCalled();
	});

	it("clears a previous conflict message when another agent is selected", async () => {
		projectApi.addProjectMember.mockRejectedValue(
			errorWithCode(ApiErrorCode.ProjectAgentHandleConflict),
		);
		renderDialog();
		const user = await selectAgentAndRole();

		await user.click(screen.getByRole("button", { name: "Add member" }));
		await waitFor(() => {
			expect(screen.getByRole("alert")).toHaveTextContent(/@dev-bot/);
		});

		await user.click(screen.getByRole("button", { name: /change/i }));
		await user.click(await screen.findByRole("button", { name: /Ops Bot/ }));

		expect(screen.queryByRole("alert")).not.toBeInTheDocument();
	});

	it("names the attempted agent handle even if selection changes while pending", async () => {
		// The web tsconfig targets a lib without Promise.withResolvers.
		let rejectInvite: (reason?: unknown) => void = () => {};
		projectApi.addProjectMember.mockImplementation(
			() =>
				new Promise<never>((_resolve, reject) => {
					rejectInvite = reject;
				}),
		);
		renderDialog();
		const user = await selectAgentAndRole();

		await user.click(screen.getByRole("button", { name: "Add member" }));
		await waitFor(() =>
			expect(projectApi.addProjectMember).toHaveBeenCalledTimes(1),
		);
		await user.click(screen.getByRole("button", { name: /change/i }));
		await user.click(await screen.findByRole("button", { name: /Ops Bot/ }));
		await act(async () => {
			rejectInvite(errorWithCode(ApiErrorCode.ProjectAgentHandleConflict));
		});

		await waitFor(() => {
			expect(screen.getByRole("alert")).toHaveTextContent(/@dev-bot/);
		});
		expect(screen.getByRole("alert")).not.toHaveTextContent(/@ops-bot/);
	});
});
