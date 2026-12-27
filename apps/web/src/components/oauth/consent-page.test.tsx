import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockGetConsent, mockDecide } = vi.hoisted(() => ({
	mockGetConsent: vi.fn(),
	mockDecide: vi.fn(),
}));

vi.mock("@/lib/oauth-api", async (importOriginal) => ({
	...(await importOriginal<typeof import("@/lib/oauth-api")>()),
	getConsent: mockGetConsent,
	decideConsent: mockDecide,
}));

import { ConsentPage } from "./consent-page";

const QUERY = "?client_id=c1&state=s1";
const info = {
	clientId: "c1",
	clientName: "Claude",
	redirectHost: "claude.ai",
	loopbackOnly: false,
	scopes: ["mcp", "offline_access"],
};
const assign = vi.fn();

function renderPage(search = QUERY) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return render(
		<QueryClientProvider client={client}>
			<ConsentPage search={search} />
		</QueryClientProvider>,
	);
}

function apiError(status: number, message = "secret server detail") {
	return { response: { status, data: { error: message } } };
}

describe("ConsentPage", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...window.location, assign },
		});
	});

	it("shows the client name, redirect host and scopes", async () => {
		mockGetConsent.mockResolvedValue(info);
		renderPage();

		expect(
			await screen.findByRole("heading", { name: /Claude/ }),
		).toBeInTheDocument();
		expect(screen.getByText("claude.ai")).toBeInTheDocument();
		expect(screen.getByText(/Use Paca tools/)).toBeInTheDocument();
		expect(screen.getByText(/Stay connected/)).toBeInTheDocument();
		expect(screen.queryByText(/loopback/i)).not.toBeInTheDocument();
		expect(mockGetConsent).toHaveBeenCalledWith(QUERY);
	});

	it("warns when the redirect is loopback only", async () => {
		mockGetConsent.mockResolvedValue({
			...info,
			redirectHost: "127.0.0.1:8123",
			loopbackOnly: true,
		});
		renderPage();

		expect(await screen.findByText(/loopback only/i)).toBeInTheDocument();
		expect(screen.getByText("127.0.0.1:8123")).toBeInTheDocument();
	});

	it("approve posts the query and goes to redirectTo", async () => {
		mockGetConsent.mockResolvedValue(info);
		mockDecide.mockResolvedValue("https://claude.ai/cb?code=abc&state=s1");
		renderPage();

		await userEvent.click(
			await screen.findByRole("button", { name: "Approve" }),
		);

		expect(mockDecide).toHaveBeenCalledWith(QUERY, true);
		await waitFor(() =>
			expect(assign).toHaveBeenCalledWith(
				"https://claude.ai/cb?code=abc&state=s1",
			),
		);
	});

	it("deny posts approve=false and goes to redirectTo", async () => {
		mockGetConsent.mockResolvedValue(info);
		mockDecide.mockResolvedValue("https://claude.ai/cb?error=access_denied");
		renderPage();

		await userEvent.click(await screen.findByRole("button", { name: "Deny" }));

		expect(mockDecide).toHaveBeenCalledWith(QUERY, false);
		await waitFor(() =>
			expect(assign).toHaveBeenCalledWith(
				"https://claude.ai/cb?error=access_denied",
			),
		);
	});

	it("does not navigate to a non-http(s) redirectTo", async () => {
		mockGetConsent.mockResolvedValue(info);
		mockDecide.mockResolvedValue("javascript:alert(1)");
		renderPage();

		await userEvent.click(
			await screen.findByRole("button", { name: "Approve" }),
		);

		expect(await screen.findByRole("alert")).toBeInTheDocument();
		expect(assign).not.toHaveBeenCalled();
	});

	it("shows a generic error for an invalid request, without the server text", async () => {
		mockGetConsent.mockRejectedValue(apiError(400));
		renderPage();

		const alert = await screen.findByRole("alert");
		expect(alert).toHaveTextContent(/not valid/i);
		expect(alert).not.toHaveTextContent("secret server detail");
		expect(
			screen.queryByRole("button", { name: "Approve" }),
		).not.toBeInTheDocument();
	});

	it("shows an error and keeps the buttons when the decision fails", async () => {
		mockGetConsent.mockResolvedValue(info);
		mockDecide.mockRejectedValue(apiError(500));
		renderPage();

		await userEvent.click(
			await screen.findByRole("button", { name: "Approve" }),
		);

		const alert = await screen.findByRole("alert");
		expect(alert).not.toHaveTextContent("secret server detail");
		expect(screen.getByRole("button", { name: "Approve" })).toBeEnabled();
		expect(assign).not.toHaveBeenCalled();
	});

	it("disables both buttons while the decision is in flight", async () => {
		mockGetConsent.mockResolvedValue(info);
		mockDecide.mockReturnValue(new Promise(() => {}));
		renderPage();

		await userEvent.click(
			await screen.findByRole("button", { name: "Approve" }),
		);

		await waitFor(() =>
			expect(screen.getByRole("button", { name: "Approve" })).toBeDisabled(),
		);
		expect(screen.getByRole("button", { name: "Deny" })).toBeDisabled();
	});

	it("errors without calling the API when the query is empty", async () => {
		renderPage("");

		expect(await screen.findByRole("alert")).toBeInTheDocument();
		expect(mockGetConsent).not.toHaveBeenCalled();
	});

	describe("an agent sign-in", () => {
		const AGENT_QUERY = "?client_id=c1&scope=agent+offline_access&agent_id=a1";
		const agentInfo = {
			...info,
			clientName: "Paca CLI (laptop)",
			redirectHost: "127.0.0.1:5000",
			loopbackOnly: true,
			scopes: ["agent", "offline_access"],
			agent: { id: "a1", name: "Builder", handle: "builder" },
		};

		it("says which agent the client will run", async () => {
			mockGetConsent.mockResolvedValue(agentInfo);
			renderPage(AGENT_QUERY);

			expect(
				await screen.findByRole("heading", {
					name: "Let Paca CLI (laptop) run Builder?",
				}),
			).toBeInTheDocument();
			expect(screen.getByText(/@builder/)).toBeInTheDocument();
			expect(screen.getByText(/Act as this agent/)).toBeInTheDocument();
		});

		it.each([
			[403, /don't have permission/i],
			[404, /was not found/i],
		])("lets the user turn it down after a %i", async (status, message) => {
			mockGetConsent.mockRejectedValue(apiError(status));
			mockDecide.mockResolvedValue("http://127.0.0.1:5000/cb?error=denied");
			renderPage(AGENT_QUERY);

			const alert = await screen.findByRole("alert");
			expect(alert).toHaveTextContent(message);
			expect(alert).not.toHaveTextContent("secret server detail");
			expect(
				screen.queryByRole("button", { name: "Approve" }),
			).not.toBeInTheDocument();
			await userEvent.click(screen.getByRole("button", { name: "Deny" }));

			expect(mockDecide).toHaveBeenCalledWith(AGENT_QUERY, false);
			await waitFor(() =>
				expect(assign).toHaveBeenCalledWith(
					"http://127.0.0.1:5000/cb?error=denied",
				),
			);
		});
	});
});
