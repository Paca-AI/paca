import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	cleanup,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { listAuditLog, exportAuditLog } = vi.hoisted(() => ({
	listAuditLog: vi.fn(),
	exportAuditLog: vi.fn(),
}));
vi.mock("@/lib/audit-api", async () => ({
	...(await vi.importActual<typeof import("@/lib/audit-api")>(
		"@/lib/audit-api",
	)),
	listAuditLog,
	exportAuditLog,
}));

import { auditFilterParams } from "@/lib/audit-api";
import { AuditLogSettings } from "./AuditLogSettings";

const entry = {
	id: "e1",
	occurred_at: "2026-12-01T10:00:00Z",
	actor_account_id: "a1",
	actor_kind: "user",
	actor_name: "Ada",
	auth_method: "session",
	action: "users.roles:replace",
	resource: "users.roles",
	target_id: "u-42",
	http_method: "PUT",
	route: "/api/v1/admin/users/{userId}/roles",
	status: 403,
	outcome: "denied",
	ip: "10.0.0.1",
	user_agent: "",
	request_id: "req-1",
	request: { role_ids: ["r1"], password: "[redacted]" },
};

function renderLog() {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<AuditLogSettings />
		</QueryClientProvider>,
	);
}

beforeEach(() => {
	vi.resetAllMocks();
});
afterEach(cleanup);

describe("AuditLogSettings", () => {
	it("lists entries, expands details and pages with the cursor", async () => {
		listAuditLog
			.mockResolvedValueOnce({
				items: [entry],
				page_size: 50,
				next_cursor: "c1",
			})
			.mockResolvedValueOnce({
				items: [
					{ ...entry, id: "e2", actor_name: "Grace", outcome: "success" },
				],
				page_size: 50,
				next_cursor: null,
			});
		renderLog();
		const user = userEvent.setup();

		expect(await screen.findByText("Ada")).toBeInTheDocument();
		expect(screen.getByText("users.roles:replace")).toBeInTheDocument();
		// "Denied" is also a filter option, so look inside the table.
		expect(
			within(screen.getByRole("table")).getByText("Denied"),
		).toBeInTheDocument();

		await user.click(screen.getByRole("button", { name: /show details/i }));
		expect(screen.getByText("u-42")).toBeInTheDocument();
		expect(screen.getByText(/\[redacted\]/)).toBeInTheDocument();

		await user.click(screen.getByRole("button", { name: /load more/i }));
		expect(await screen.findByText("Grace")).toBeInTheDocument();
		expect(listAuditLog).toHaveBeenLastCalledWith({}, "c1");
		expect(
			screen.queryByRole("button", { name: /load more/i }),
		).not.toBeInTheDocument();
	});

	it("refetches with the chosen filters", async () => {
		listAuditLog.mockResolvedValue({
			items: [],
			page_size: 50,
			next_cursor: null,
		});
		renderLog();
		const user = userEvent.setup();
		await screen.findByText(/no entries match/i);

		await user.selectOptions(screen.getByLabelText("Area"), "roles");
		await user.selectOptions(screen.getByLabelText("Outcome"), "denied");

		await waitFor(() =>
			expect(listAuditLog).toHaveBeenLastCalledWith(
				{ resource: "roles", outcome: "denied" },
				undefined,
			),
		);
	});
});

describe("auditFilterParams", () => {
	it("makes the end day inclusive by sending the start of the next day", () => {
		const p = auditFilterParams({ fromDay: "2026-12-01", toDay: "2026-12-01" });
		const span = new Date(p.to).getTime() - new Date(p.from).getTime();
		expect(span).toBe(24 * 60 * 60 * 1000);
	});
});
