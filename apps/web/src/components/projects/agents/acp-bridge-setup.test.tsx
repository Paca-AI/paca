import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

vi.mock("@/lib/agent-api", () => {
	const status = () => ({
		queryKey: ["bridge-status"],
		queryFn: async () => ({ connected: false }),
	});
	return {
		acpBridgeStatusQueryOptions: status,
		globalAcpBridgeStatusQueryOptions: status,
		generateAcpBridgeToken: vi.fn(),
		generateGlobalAcpBridgeToken: vi.fn(),
		generateAgentMCPKey: vi.fn(),
		generateGlobalAgentMCPKey: vi.fn(),
	};
});

import { oauthEnabledQueryOptions } from "@/lib/oauth-api";
import { AcpBridgeSetup } from "./acp-bridge-setup";

function renderSetup({
	oauth,
	projectId = "p1",
}: {
	oauth: boolean;
	projectId?: string;
}) {
	const client = new QueryClient();
	client.setQueryData(oauthEnabledQueryOptions.queryKey, oauth);
	return render(
		<QueryClientProvider client={client}>
			<AcpBridgeSetup
				projectId={projectId || undefined}
				agentId="a1"
				acpProvider="claude-code"
				hasToken={false}
				hasKey={false}
				canWrite
				onTokenGenerated={() => {}}
			/>
		</QueryClientProvider>,
	);
}

const origin = window.location.origin;

describe("AcpBridgeSetup", () => {
	it("signs in with OAuth, with no token or key to copy", () => {
		renderSetup({ oauth: true });

		expect(screen.getByText("paca agent auth claude-code")).toBeInTheDocument();
		expect(
			screen.getByText(`paca agent login a1 --project p1 --server ${origin}`),
		).toBeInTheDocument();
		expect(
			screen.getByText(`paca agent bridge a1 --server ${origin}`),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Generate token" }),
		).not.toBeInTheDocument();
	});

	it("leaves out the project for a global agent", () => {
		renderSetup({ oauth: true, projectId: "" });

		expect(
			screen.getByText(`paca agent login a1 --server ${origin}`),
		).toBeInTheDocument();
	});

	it("still offers the token and API key, and the way back", async () => {
		renderSetup({ oauth: true });

		await userEvent.click(
			screen.getByRole("button", {
				name: "Use a token and API key instead",
			}),
		);
		expect(
			screen.getByRole("button", { name: "Generate token" }),
		).toBeInTheDocument();

		await userEvent.click(
			screen.getByRole("button", { name: "Sign in with OAuth instead" }),
		);
		expect(screen.getByText(/paca agent login/)).toBeInTheDocument();
	});

	it("uses the token and API key when the server has OAuth off", () => {
		renderSetup({ oauth: false });

		expect(
			screen.getByRole("button", { name: "Generate token" }),
		).toBeInTheDocument();
		expect(screen.queryByText(/paca agent login/)).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Sign in with OAuth instead" }),
		).not.toBeInTheDocument();
	});
});
