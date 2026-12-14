import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { OwnerPill } from "./pills";

const get = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get } },
}));
const permitted = vi.hoisted(() => ({ users: true }));
vi.mock("@/hooks/use-permissions", () => ({
	usePermissions: () => ({ hasPermission: () => permitted.users }),
}));

const userRequests = () =>
	get.mock.calls.filter(
		([url]) =>
			String(url).includes("/users") && !String(url).includes("/users/me"),
	);

function renderPill(onChange = vi.fn()) {
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<OwnerPill
				value="u1"
				owner={{ id: "u1", name: "Ada" }}
				onChange={onChange}
			/>
		</QueryClientProvider>,
	);
	return onChange;
}

describe("OwnerPill", () => {
	beforeEach(() => {
		permitted.users = true;
		get.mockReset().mockImplementation(async (url: string) => ({
			data: {
				data: url.includes("/users/me")
					? { id: "me", username: "me", full_name: "Me Myself" }
					: {
							items: [{ id: "u2", username: "bo", full_name: "Bo" }],
							next_cursor: null,
						},
			},
		}));
	});

	it("lists no users until it is opened", async () => {
		renderPill();
		await waitFor(() => expect(get).toHaveBeenCalled());
		expect(userRequests()).toHaveLength(0);

		fireEvent.click(screen.getByRole("button", { name: "Owner" }));
		await screen.findByText("Bo");
		expect(userRequests()).toHaveLength(1);
	});

	it("saves the picked user", async () => {
		const onChange = renderPill();
		fireEvent.click(screen.getByRole("button", { name: "Owner" }));
		fireEvent.click(await screen.findByText("Bo"));
		expect(onChange).toHaveBeenCalledWith("u2");
	});

	it("offers only oneself and the owner without users:read", async () => {
		permitted.users = false;
		renderPill();
		fireEvent.click(screen.getByRole("button", { name: "Owner" }));
		await screen.findByText("Me Myself");
		expect(userRequests()).toHaveLength(0);
	});
});
