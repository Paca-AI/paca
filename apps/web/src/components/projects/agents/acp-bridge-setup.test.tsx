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

function renderWithServer(server: string) {
	const run = `paca-acp-bridge run --agent-id a1 --server ${server}`;
	const client = new QueryClient();
	client.setQueryData(oauthEnabledQueryOptions.queryKey, false);
	render(
		<QueryClientProvider client={client}>
			<AcpBridgeSetup
				projectId="p1"
				agentId="a1"
				acpProvider="claude-code"
				hasToken
				hasKey={false}
				canWrite
				onTokenGenerated={() => {}}
				initialToken={{
					token: "t",
					run_command: `PACA_ACP_TOKEN=t ${run}`,
					run_command_powershell: `$env:PACA_ACP_TOKEN='t'; ${run}`,
				}}
			/>
		</QueryClientProvider>,
	);
}

describe("AcpBridgeSetup plaintext warning", () => {
	it.each([
		"http://192.168.1.10",
		"http://paca.lan:8080",
		"ws://paca.lan",
	])("warns for %s and leaves the opt-out to the user", (server) => {
		renderWithServer(server);
		expect(screen.getByRole("alert")).toHaveTextContent("--allow-insecure");
		expect(screen.getByText(/^PACA_ACP_TOKEN=t/)).not.toHaveTextContent(
			"--allow-insecure",
		);
	});

	it.each([
		"https://paca.example.com",
		"http://localhost",
		"http://127.0.0.1:3000",
		"http://[::1]:3000",
	])("does not warn for %s", (server) => {
		renderWithServer(server);
		expect(screen.queryByRole("alert")).not.toBeInTheDocument();
	});
});

describe("AcpBridgeSetup plaintext warning when signing in", () => {
	it("warns next to the bridge command on a plain HTTP origin", () => {
		vi.stubGlobal("location", {
			...window.location,
			origin: "http://paca.lan",
		});
		renderSetup({ oauth: true });
		expect(screen.getByRole("alert")).toHaveTextContent("--allow-insecure");
		vi.unstubAllGlobals();
	});
});
