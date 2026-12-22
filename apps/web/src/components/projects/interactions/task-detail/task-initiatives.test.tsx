import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { taskInitiativesQueryOptions } from "@/lib/initiative-api";
import { TaskInitiatives } from "./task-initiatives";

const { get, hasPermission } = vi.hoisted(() => ({
	get: vi.fn(),
	hasPermission: vi.fn(),
}));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get } } }));
vi.mock("@/hooks/use-permissions", () => ({
	usePermissions: () => ({ hasPermission }),
}));
vi.mock("@tanstack/react-router", () => ({
	Link: ({
		params,
		children,
		"aria-label": label,
	}: {
		params: { initiativeId: string };
		children: React.ReactNode;
		"aria-label"?: string;
	}) => (
		<a href={`/initiatives/${params.initiativeId}`} aria-label={label}>
			{children}
		</a>
	),
}));

const items = [
	{ id: "one", title: "Delivery estimates", inherited: false },
	{ id: "two", title: "Faster checkout", inherited: true },
];

function view(client: QueryClient, taskId = "t") {
	return (
		<QueryClientProvider client={client}>
			<TaskInitiatives projectId="p" taskId={taskId} />
		</QueryClientProvider>
	);
}

describe("TaskInitiatives", () => {
	beforeEach(() => {
		get.mockReset().mockResolvedValue({ data: { data: { items } } });
		hasPermission
			.mockReset()
			.mockImplementation((action) => action === "initiatives:read");
	});
	afterEach(cleanup);

	it("links each initiative and only marks inherited links", async () => {
		render(view(new QueryClient()));
		const direct = await screen.findByRole("link", {
			name: "Delivery estimates",
		});
		expect(direct).toHaveAttribute("href", "/initiatives/one");
		expect(
			screen.getByRole("link", { name: "Faster checkout (Inherited)" }),
		).toHaveAttribute("href", "/initiatives/two");
		expect(get).toHaveBeenCalledWith(
			"/projects/p/tasks/t/initiatives",
			expect.anything(),
		);
	});

	it("neither fetches nor shows cached links without workspace access", () => {
		const client = new QueryClient();
		client.setQueryData(taskInitiativesQueryOptions("p", "t").queryKey, items);
		hasPermission.mockReturnValue(false);
		const { container } = render(view(client));
		expect(container).toBeEmptyDOMElement();
		expect(get).not.toHaveBeenCalled();
	});

	it("hides previously loaded links when a refresh is denied", async () => {
		const client = new QueryClient();
		const { container } = render(view(client));
		await screen.findByRole("link", { name: "Delivery estimates" });

		get.mockRejectedValueOnce(new Error("Forbidden"));
		await client.invalidateQueries({
			queryKey: taskInitiativesQueryOptions("p", "t").queryKey,
		});
		await waitFor(() => expect(container).toBeEmptyDOMElement());
	});

	it("drops the old links when switching to an unlinked task", async () => {
		const client = new QueryClient();
		const { container, rerender } = render(view(client));
		await screen.findByRole("list", { name: "Initiatives" });
		get.mockResolvedValue({ data: { data: { items: [] } } });
		rerender(view(client, "other"));
		await waitFor(() => expect(client.isFetching()).toBe(0));
		expect(get).toHaveBeenCalledTimes(2);
		expect(container).toBeEmptyDOMElement();
	});
});
