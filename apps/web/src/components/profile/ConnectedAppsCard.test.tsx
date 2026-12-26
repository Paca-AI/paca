import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithQueries } from "@/test/render-with-queries";
import { ConnectedAppsCard } from "./ConnectedAppsCard";

const http = vi.hoisted(() => ({ get: vi.fn(), delete: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

const mcp = {
	clientId: "claude",
	clientName: "Claude",
	redirectHost: "claude.ai",
	scopes: ["mcp"],
	createdAt: "2026-10-01T10:00:00Z",
	lastUsedAt: null,
};
const agent = {
	...mcp,
	clientId: "cli",
	clientName: "Paca CLI (laptop)",
	scopes: ["agent"],
	agentId: "a1",
	agentName: "Builder",
};

function serve(apps: object[] = [mcp, agent]) {
	http.get.mockResolvedValue({ data: { data: apps } });
}

beforeEach(() => vi.clearAllMocks());

describe("ConnectedAppsCard", () => {
	it("lists apps and names the agent one acts as", async () => {
		serve();
		renderWithQueries(<ConnectedAppsCard />);

		expect(await screen.findByText("Claude")).toBeInTheDocument();
		expect(screen.getByText(/as agent Builder/)).toBeInTheDocument();
		expect(http.get).toHaveBeenCalledWith("/users/me/oauth-connectors");
	});

	it("disconnects an app after confirming", async () => {
		serve();
		http.delete.mockResolvedValue({ status: 204 });
		const user = userEvent.setup();
		renderWithQueries(<ConnectedAppsCard />);

		await user.click(
			await screen.findByRole("button", {
				name: "Disconnect Paca CLI (laptop)",
			}),
		);
		expect(http.delete).not.toHaveBeenCalled();
		await user.click(
			within(screen.getByRole("dialog")).getByRole("button", {
				name: "Disconnect",
			}),
		);

		await waitFor(() =>
			expect(http.delete).toHaveBeenCalledWith(
				"/users/me/oauth-connectors/cli",
			),
		);
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
	});

	it("says when nothing is connected", async () => {
		serve([]);
		renderWithQueries(<ConnectedAppsCard />);

		expect(
			await screen.findByText("No apps are connected."),
		).toBeInTheDocument();
	});

	it("is not shown when the server has OAuth off", async () => {
		http.get.mockRejectedValue({ response: { status: 404 } });
		const { container } = renderWithQueries(<ConnectedAppsCard />);

		await waitFor(() => expect(container).toBeEmptyDOMElement());
	});
});
