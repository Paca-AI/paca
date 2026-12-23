import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithQueries } from "@/test/render-with-queries";
import { OAuthClientsSettings } from "./OAuthClientsSettings";

const http = vi.hoisted(() => ({
	get: vi.fn(),
	put: vi.fn(),
	delete: vi.fn(),
}));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

const claudeCallback = "https://claude.ai/api/mcp/auth_callback";
const geminiCallback =
	"https://oauth-redirect.googleusercontent.com/r/client-id";

beforeEach(() => vi.clearAllMocks());

describe("OAuthClientsSettings", () => {
	it("shows the env default and saves an edited list", async () => {
		http.get.mockResolvedValue({
			data: {
				data: {
					redirect_uri_allowlist: [claudeCallback],
					defaults_from_environment: true,
				},
			},
		});
		http.put.mockResolvedValue({
			data: {
				data: {
					redirect_uri_allowlist: [geminiCallback],
					defaults_from_environment: false,
				},
			},
		});
		renderWithQueries(<OAuthClientsSettings />);

		const input = await screen.findByDisplayValue(claudeCallback);
		expect(http.get).toHaveBeenCalledWith(
			"/admin/settings/oauth-redirect-uri-allowlist",
		);
		expect(
			screen.getByText(/environment default is in effect/i),
		).toBeInTheDocument();

		fireEvent.change(input, { target: { value: geminiCallback } });
		fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith(
				"/admin/settings/oauth-redirect-uri-allowlist",
				{ redirect_uri_allowlist: [geminiCallback] },
			),
		);
		await waitFor(() =>
			expect(
				screen.queryByText(/environment default is in effect/i),
			).not.toBeInTheDocument(),
		);
	});

	it("resets to the server default", async () => {
		http.get.mockResolvedValue({
			data: {
				data: {
					redirect_uri_allowlist: [geminiCallback],
					defaults_from_environment: false,
				},
			},
		});
		http.delete.mockResolvedValue({
			data: {
				data: {
					redirect_uri_allowlist: [claudeCallback],
					defaults_from_environment: true,
				},
			},
		});
		renderWithQueries(<OAuthClientsSettings />);

		await screen.findByDisplayValue(geminiCallback);
		fireEvent.click(
			screen.getByRole("button", { name: "Reset to server default" }),
		);

		await waitFor(() =>
			expect(http.delete).toHaveBeenCalledWith(
				"/admin/settings/oauth-redirect-uri-allowlist",
			),
		);
		expect(await screen.findByDisplayValue(claudeCallback)).toBeInTheDocument();
	});
});

it("shows a load error with retry", async () => {
	http.get.mockRejectedValue(new Error("boom"));
	renderWithQueries(<OAuthClientsSettings />);

	expect(
		await screen.findByText(/could not load the oauth redirect uri allowlist/i),
	).toBeInTheDocument();

	http.get.mockResolvedValue({
		data: {
			data: {
				redirect_uri_allowlist: [claudeCallback],
				defaults_from_environment: true,
			},
		},
	});
	fireEvent.click(screen.getByRole("button", { name: "Retry" }));

	expect(await screen.findByDisplayValue(claudeCallback)).toBeInTheDocument();
});

it("shows the API validation message when saving fails", async () => {
	http.get.mockResolvedValue({
		data: {
			data: {
				redirect_uri_allowlist: [claudeCallback],
				defaults_from_environment: false,
			},
		},
	});
	http.put.mockRejectedValue({
		response: {
			data: { error: "invalid oauth redirect uri: entry is loopback" },
		},
	});
	renderWithQueries(<OAuthClientsSettings />);

	fireEvent.change(await screen.findByDisplayValue(claudeCallback), {
		target: { value: "http://localhost:3000/cb" },
	});
	fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

	expect(
		await screen.findByText(/invalid oauth redirect uri/i),
	).toBeInTheDocument();
});
