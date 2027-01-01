// Who may edit an agent on its page. A project's own agent follows the project's
// agents:write; a global agent is shared by every project it is invited into,
// so the API asks for the workspace's.

import { cleanup, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/api-client", () => ({
	// Everything these tests read is seeded, so other requests stay pending.
	apiClient: { instance: { get: () => new Promise(() => {}) } },
	onTokenRefreshed: () => () => {},
}));
vi.mock("./agent-detail-header", () => ({ AgentDetailHeader: () => null }));

import {
	type Agent,
	type AgentEnvVar,
	type AgentMCPServer,
	type AgentScope,
	agentEnvVarsQueryOptions,
	agentMCPServersQueryOptions,
	agentQueryOptions,
} from "@/lib/agent-api";
import {
	type MyProjectAccess,
	myProjectAccessQueryOptions,
} from "@/lib/project-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { AgentDetailView } from "./agent-detail";

const P = "p1";
const A = "a1";

function openAgent(
	scope: AgentScope,
	{
		workspace = [],
		project = [],
	}: { workspace?: string[]; project?: string[] },
) {
	const { client, rerender } = renderWithQueries(<div />, {
		permissions: workspace,
	});
	client.setQueryData(myProjectAccessQueryOptions(P).queryKey, {
		actions: ["agents:read", ...project],
	} as MyProjectAccess);
	client.setQueryData(agentQueryOptions(P, A).queryKey, {
		id: A,
		project_id: scope === "project" ? P : "",
		agent_scope: scope,
		name: "Release Bot",
		description: "",
		agent_type: "llm",
		llm_provider: "anthropic",
		llm_model: "some-model",
		llm_base_url: "https://llm.example",
		system_prompt: "",
		git_committer_name: "",
		git_committer_email: "",
		parallelism_limit: 1,
	} as unknown as Agent);
	client.setQueryData(agentMCPServersQueryOptions(P, A).queryKey, [
		{ id: "s1", server_name: "tracker", transport: "stdio", is_enabled: true },
	] as AgentMCPServer[]);
	client.setQueryData(agentEnvVarsQueryOptions(P, A).queryKey, [
		{ id: "v1", key: "GITHUB_TOKEN", value: "***" },
	] as AgentEnvVar[]);
	rerender(<AgentDetailView projectId={P} agentId={A} />);
}

const description = () =>
	screen.findByPlaceholderText("What is this agent for?");

describe("AgentDetailView write access inside a project", () => {
	beforeEach(() => {
		window.location.hash = "";
	});

	it("a project role cannot edit an invited global agent", async () => {
		openAgent("global", { project: ["agents:write"] });
		expect(await description()).toBeDisabled();

		await userEvent.click(screen.getByRole("tab", { name: "MCP Servers" }));
		expect(
			screen.queryByRole("button", { name: "Add server" }),
		).not.toBeInTheDocument();
	});

	it("the workspace's agents:write can edit an invited global agent", async () => {
		openAgent("global", { workspace: ["agents:write"] });
		expect(await description()).toBeEnabled();

		await userEvent.click(screen.getByRole("tab", { name: "MCP Servers" }));
		expect(
			screen.getByRole("button", { name: "Add server" }),
		).toBeInTheDocument();
	});

	it("a project role can edit the project's own agent", async () => {
		openAgent("project", { project: ["agents:write"] });
		expect(await description()).toBeEnabled();
	});

	it("the project's own agent stays read-only without agents:write in the project", async () => {
		openAgent("project", { workspace: ["agents:write"] });
		expect(await description()).toBeDisabled();
	});

	it.each([
		{ tab: "MCP Servers", row: "tracker" },
		{ tab: "Environment", row: "GITHUB_TOKEN" },
	])("editing and removing a row need write access ($tab)", async ({
		tab,
		row,
	}) => {
		openAgent("project", {});
		await userEvent.click(await screen.findByRole("tab", { name: tab }));
		expect(screen.getByText(row)).toBeInTheDocument();
		for (const action of ["Edit", "Remove"]) {
			expect(
				screen.queryByRole("button", { name: `${action} ${row}` }),
			).not.toBeInTheDocument();
		}
		cleanup();

		openAgent("project", { project: ["agents:write"] });
		await userEvent.click(await screen.findByRole("tab", { name: tab }));
		for (const action of ["Edit", "Remove"]) {
			expect(
				screen.getByRole("button", { name: `${action} ${row}` }),
			).toBeInTheDocument();
		}
	});
});
