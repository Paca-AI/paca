import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Link: ({ children, ...props }: { children?: React.ReactNode }) => (
		<a href="/projects/p-1" {...props}>
			{children}
		</a>
	),
}));
const { get, post } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get, post } } }));
const getProjectImport = {
	mockResolvedValue: (v: unknown) =>
		get.mockResolvedValue({ data: { data: v } }),
};
const retryProjectImport = {
	mockResolvedValue: (v: unknown) =>
		post.mockResolvedValue({ data: { data: v } }),
};

import type { ProjectImport } from "@/lib/import-api";
import { ImportProgress } from "./import-progress";

const base: ProjectImport = {
	id: "imp-1",
	project_id: "p-1",
	source: "jira",
	source_site: "acme.atlassian.net",
	source_key: "OPS",
	status: "processing",
	phase: "issues",
	progress: {
		issues_total: 200,
		issues_done: 50,
		comments: 30,
		sprints: 2,
		links: 0,
		attachments: 17,
		fields: 4,
		members: 3,
	},
	report: {},
	created_at: "2026-12-20T10:00:00Z",
	updated_at: "2026-12-20T10:01:00Z",
};

function renderProgress() {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<ImportProgress projectId="p-1" importId="imp-1" />
		</QueryClientProvider>,
	);
}

beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

describe("ImportProgress", () => {
	it("shows the phase and how many issues are in", async () => {
		getProjectImport.mockResolvedValue(base);
		renderProgress();
		expect(await screen.findByText("Importing issues")).toBeVisible();
		expect(get).toHaveBeenCalledWith("/projects/p-1/imports/imp-1");
		expect(screen.getByText("50 of 200 issues")).toBeVisible();
		expect(screen.getByText("Importing")).toBeVisible();
		expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	});

	it("reports what was left out once done", async () => {
		getProjectImport.mockResolvedValue({
			...base,
			status: "completed",
			phase: "done",
			report: {
				notes: [
					{ code: "restricted_comment", count: 2 },
					{ code: "link_type_mapped", detail: "Cloners", count: 1 },
					{ code: "field_skipped", detail: "SLA", count: 9 },
					{ code: "security_dropped", detail: "Staff only", count: 5 },
				],
				unmatched_people: [{ account_id: "acc-cy", name: "Cy Twombly" }],
			},
		});
		renderProgress();
		expect(await screen.findByText("Done")).toBeVisible();
		expect(screen.getByText("Restricted comments left out")).toBeVisible();
		expect(screen.getByText("Cloners")).toBeVisible();
		expect(screen.getByText("Custom field values left out")).toBeVisible();
		expect(screen.getByText("SLA")).toBeVisible();
		// Issues that became visible to more people are listed first.
		expect(screen.getAllByRole("listitem")[0]).toHaveTextContent(
			"Issues restricted in Jira, now visible to the whole projectStaff only5",
		);
		expect(screen.getByText(/^Never imported: change history/)).toBeVisible();
		expect(screen.getByText("Cy Twombly")).toBeVisible();
		// A link styled as a button.
		expect(screen.getByText("Open project").closest("a")).toHaveAttribute(
			"href",
			"/projects/p-1",
		);
	});

	it("says when there is nothing to review", async () => {
		getProjectImport.mockResolvedValue({
			...base,
			status: "completed",
			phase: "done",
		});
		renderProgress();
		expect(await screen.findByText("Nothing to review.")).toBeVisible();
		expect(screen.getByText("Custom fields").closest("div")).toHaveTextContent(
			"4",
		);
		expect(screen.queryAllByRole("listitem")).toHaveLength(0);
	});

	it("retries a failed import", async () => {
		getProjectImport.mockResolvedValue({
			...base,
			status: "failed",
			error_message: "Jira could not be reached.",
		});
		retryProjectImport.mockResolvedValue({ ...base, status: "pending" });
		renderProgress();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Jira could not be reached.",
		);
		await userEvent
			.setup()
			.click(screen.getByRole("button", { name: "Retry" }));
		expect(post).toHaveBeenCalledWith("/projects/p-1/imports/imp-1/retry");
		expect(await screen.findByText("Queued")).toBeVisible();
	});
});
