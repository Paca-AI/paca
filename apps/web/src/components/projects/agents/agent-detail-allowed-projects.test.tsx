import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";

const updateGlobalAgent = vi.hoisted(() => vi.fn());
vi.mock("@/lib/agent-api", async () => ({
	...(await vi.importActual<typeof import("@/lib/agent-api")>(
		"@/lib/agent-api",
	)),
	updateGlobalAgent,
}));
vi.mock("./agent-detail-header", () => ({ AgentDetailHeader: () => null }));

import { type Agent, globalAgentQueryOptions } from "@/lib/agent-api";
import { getMemberDirectory } from "@/lib/member-directory";
import { projectMembersKey } from "@/lib/project-api";
import { projectGroupsQueryOptions } from "@/lib/project-group-api";
import { platformRolesInfiniteQueryOptions } from "@/lib/role-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { AgentDetailView } from "./agent-detail";

it("refreshes who has access after the allowed projects of an agent changed", async () => {
	const agent = {
		id: "a1",
		name: "Release Bot",
		description: "",
		agent_scope: "global",
		agent_type: "llm",
		llm_provider: "anthropic",
		llm_model: "some-model",
		llm_base_url: "https://llm.example",
		system_prompt: "",
		git_committer_name: "",
		git_committer_email: "",
		parallelism_limit: 1,
		allowed_project_ids: null,
	} as unknown as Agent;
	updateGlobalAgent.mockResolvedValue({ ...agent, allowed_project_ids: [] });
	const { client, rerender } = renderWithQueries(<div />, {
		permissions: ["agents:write"],
	});
	client.setQueryData(globalAgentQueryOptions("a1").queryKey, agent);
	client.setQueryData(projectMembersKey("p1"), { pages: [], pageParams: [] });
	client.setQueryData(projectGroupsQueryOptions.queryKey, []);
	const directory = vi.spyOn(getMemberDirectory("p1"), "invalidate");
	rerender(<AgentDetailView agentId="a1" />);

	const user = userEvent.setup();
	await user.click(
		await screen.findByRole("switch", {
			name: "Restrict to specific projects",
		}),
	);
	await user.click(screen.getByRole("button", { name: "Save changes" }));

	await waitFor(() => expect(directory).toHaveBeenCalled());
	expect(updateGlobalAgent.mock.calls[0][1].allowed_project_ids).toEqual([]);
	for (const key of [
		projectMembersKey("p1"),
		projectGroupsQueryOptions.queryKey,
		platformRolesInfiniteQueryOptions("").queryKey,
	]) {
		expect(client.getQueryState(key)?.isInvalidated).toBe(true);
	}
});
