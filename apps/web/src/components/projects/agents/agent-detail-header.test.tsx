import { screen } from "@testing-library/react";
import { assert, describe, it, vi } from "vitest";
import type { Agent } from "@/lib/agent-api";
import { renderWithQueries } from "@/test/render-with-queries";

const CREATOR_ID = "creator-1";

vi.mock("@/components/shared/avatar-upload", () => ({
	AvatarUpload: () => <div data-testid="avatar-upload" />,
}));

const directoryState = vi.hoisted(() => ({ resolved: true }));

vi.mock("@/lib/member-directory", () => ({
	getMemberDirectory: () => ({
		get: (id: string) =>
			id === CREATOR_ID
				? {
						id: "member-1",
						project_id: "proj-1",
						user_id: CREATOR_ID,
						roles: [],
						username: "jane",
						full_name: "Jane Creator",
					}
				: undefined,
		isResolved: () => directoryState.resolved,
		subscribe: () => () => undefined,
		getVersion: () => 0,
	}),
}));

import { AgentDetailHeader } from "./agent-detail-header";

function makeAgent(overrides: Partial<Agent> = {}): Agent {
	return {
		id: "agent-1",
		agent_scope: "project",
		name: "Reviewer",
		handle: "reviewer",
		description: "",
		agent_type: "llm",
		llm_provider: "anthropic",
		llm_model: "claude-sonnet-4-6",
		llm_base_url: "https://api.anthropic.com",
		has_acp_bridge_token: false,
		has_mcp_api_key: false,
		system_prompt: "",
		git_committer_name: "",
		git_committer_email: "",
		docker_enabled: false,
		parallelism_limit: 1,
		assigned_comment_trigger: false,
		assigned_comment_window_minutes: 0,
		created_by: CREATOR_ID,
		created_at: "2026-01-02T03:04:05Z",
		updated_at: "2026-02-03T04:05:06Z",
		...overrides,
	} as Agent;
}

describe("AgentDetailHeader metadata", () => {
	it("shows the creator name resolved from the member directory", () => {
		renderWithQueries(
			<AgentDetailHeader
				agent={makeAgent()}
				projectId="proj-1"
				canWrite={true}
			/>,
		);
		assert.isNotNull(screen.getByText("Created by"));
		assert.isNotNull(screen.getByText("Jane Creator"));
		assert.isNotNull(screen.getByText("Created"));
		assert.isNotNull(screen.getByText("Updated"));
		assert.lengthOf(screen.getAllByText(/2026/), 2);
	});

	it("omits the creator row at global scope", () => {
		renderWithQueries(
			<AgentDetailHeader agent={makeAgent()} canWrite={true} />,
		);
		assert.isNull(screen.queryByText("Created by"));
		assert.isNotNull(screen.getByText("Created"));
	});

	it("shows a placeholder while the creator lookup is pending", () => {
		directoryState.resolved = false;
		try {
			renderWithQueries(
				<AgentDetailHeader
					agent={makeAgent()}
					projectId="proj-1"
					canWrite={true}
				/>,
			);
			assert.isNotNull(screen.getByText("Created by"));
			assert.isNotNull(screen.getByText("—"));
			assert.isNull(screen.queryByText("Unknown"));
		} finally {
			directoryState.resolved = true;
		}
	});

	it("omits the creator row when the API returned no creator", () => {
		renderWithQueries(
			<AgentDetailHeader
				agent={makeAgent({ created_by: null })}
				projectId="proj-1"
				canWrite={true}
			/>,
		);
		assert.isNull(screen.queryByText("Created by"));
		assert.isNotNull(screen.getByText("Created"));
		assert.isNotNull(screen.getByText("Updated"));
	});
});
