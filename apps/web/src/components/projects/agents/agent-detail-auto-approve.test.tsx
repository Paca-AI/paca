// The auto-approve switch of an ACP agent's settings.

import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

const patch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({
	// Everything this test reads is seeded, so other requests stay pending.
	apiClient: { instance: { get: () => new Promise(() => {}), patch } },
	onTokenRefreshed: () => () => {},
}));
vi.mock("./agent-detail-header", () => ({ AgentDetailHeader: () => null }));

import {
	type Agent,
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

function openAgent(settings: Partial<Agent>, actions = ["agents:write"]) {
	const { client, rerender } = renderWithQueries(<div />);
	client.setQueryData(myProjectAccessQueryOptions(P).queryKey, {
		actions: ["agents:read", ...actions],
	} as MyProjectAccess);
	client.setQueryData(agentQueryOptions(P, A).queryKey, {
		id: A,
		project_id: P,
		agent_scope: "project",
		name: "Local Bot",
		description: "",
		agent_type: "acp",
		acp_provider: "claude-code",
		parallelism_limit: 1,
		...settings,
	} as Agent);
	client.setQueryData(agentMCPServersQueryOptions(P, A).queryKey, []);
	rerender(<AgentDetailView projectId={P} agentId={A} />);
	return screen.findByRole("switch", {
		name: "Auto-approve permission requests",
	});
}

describe("AgentDetailView auto-approve", () => {
	beforeEach(() => {
		window.location.hash = "";
		patch.mockReset().mockReturnValue(new Promise(() => {}));
	});

	it("saves the switch with the agent's settings", async () => {
		const autoApprove = await openAgent({ acp_auto_approve: true });
		expect(autoApprove).toBeChecked();
		await userEvent.click(autoApprove);
		await userEvent.click(screen.getByRole("button", { name: /^save/i }));
		await waitFor(() => expect(patch).toHaveBeenCalledTimes(1));
		expect(patch.mock.calls[0][1]).toMatchObject({ acp_auto_approve: false });
	});

	it("leaves the setting alone when something else is saved", async () => {
		await openAgent({ acp_auto_approve: true });
		await userEvent.type(
			screen.getByPlaceholderText("What is this agent for?"),
			"Fixes bugs",
		);
		await userEvent.click(screen.getByRole("button", { name: /^save/i }));
		await waitFor(() => expect(patch).toHaveBeenCalledTimes(1));
		expect(patch.mock.calls[0][1]).toMatchObject({ description: "Fixes bugs" });
		expect(patch.mock.calls[0][1]).not.toHaveProperty("acp_auto_approve");
	});

	it("shows an agent that asks first, and is read-only without agents:write", async () => {
		const autoApprove = await openAgent({ acp_auto_approve: false }, []);
		expect(autoApprove).not.toBeChecked();
		expect(autoApprove).toHaveAttribute("aria-disabled", "true");
	});
});
