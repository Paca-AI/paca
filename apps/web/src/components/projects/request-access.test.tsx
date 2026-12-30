import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", () => ({
	Link: ({ to, children }: { to: string; children: ReactNode }) => (
		<a href={to}>{children}</a>
	),
}));
const http = vi.hoisted(() => ({ post: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

import { RequestAccess } from "./request-access";

beforeEach(() => {
	http.post.mockReset().mockResolvedValue({});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<RequestAccess projectId="p1" />
		</QueryClientProvider>,
	);
});

const submit = () =>
	userEvent.click(screen.getByRole("button", { name: "Request access" }));

it("sends the request with its message and says what happens next", async () => {
	await userEvent.type(
		screen.getByLabelText("Message (optional)"),
		"  I review the designs ",
	);
	await submit();
	expect(await screen.findByRole("status")).toHaveTextContent("Request sent");
	expect(http.post).toHaveBeenCalledExactlyOnceWith(
		"/projects/p1/access-requests",
		{ message: "I review the designs" },
	);
	expect(
		screen.queryByRole("button", { name: "Request access" }),
	).not.toBeInTheDocument();
	expect(screen.getByRole("link", { name: "Back to home" })).toHaveAttribute(
		"href",
		"/home",
	);
});

it("keeps the form when the request could not be sent", async () => {
	http.post.mockRejectedValueOnce(new Error("offline"));
	await submit();
	expect(await screen.findByRole("alert")).toHaveTextContent(
		"Couldn't send your request",
	);
	await submit();
	expect(await screen.findByRole("status")).toBeInTheDocument();
});
