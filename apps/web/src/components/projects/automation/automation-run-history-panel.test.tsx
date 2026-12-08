import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AutomationRun, AutomationRunStep } from "@/lib/automation-api";
import {
	AutomationRunHistoryPanel,
	formatStepError,
	formatStepSnapshot,
} from "./automation-run-history-panel";

const listRunStepsMock = vi.hoisted(() => vi.fn());

vi.mock("@/lib/automation-api", async (importOriginal) => {
	const actual =
		await importOriginal<typeof import("@/lib/automation-api")>();
	return {
		...actual,
		automationRunStepsQueryOptions: (
			projectId: string,
			automationId: string,
			runId: string,
		) => ({
			queryKey: ["automation-run-steps", projectId, automationId, runId],
			queryFn: () => listRunStepsMock(projectId, automationId, runId),
		}),
	};
});

function wrapper({ children }: { children: ReactNode }) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

const makeRun = (overrides: Partial<AutomationRun> = {}): AutomationRun => ({
	id: "run-1",
	automation_id: "auto-1",
	trigger_node_id: "node-trigger",
	task_id: "task-1",
	status: "failed",
	started_at: "2026-12-08T10:00:00Z",
	finished_at: "2026-12-08T10:00:05Z",
	...overrides,
});

const makeStep = (
	overrides: Partial<AutomationRunStep> = {},
): AutomationRunStep => ({
	id: "step-1",
	run_id: "run-1",
	node_id: "node-1",
	status: "completed",
	input_snapshot: null,
	output_snapshot: null,
	executed_at: "2026-12-08T10:00:02Z",
	...overrides,
});

beforeEach(() => {
	listRunStepsMock.mockReset();
});

describe("formatStepSnapshot", () => {
	it("returns null for null, undefined, or empty objects", () => {
		expect(formatStepSnapshot(null)).toBeNull();
		expect(formatStepSnapshot(undefined)).toBeNull();
		expect(formatStepSnapshot({})).toBeNull();
	});

	it("redacts sensitive keys and Bearer/Basic token values recursively", () => {
		const formatted = formatStepSnapshot({
			url: "https://api.example.com/hook",
			headers: {
				Authorization: "Bearer super-secret-token",
				"X-Api-Key": "sk-12345",
				"Content-Type": "application/json",
			},
			nested: {
				password: "hunter2",
				customHeader: "Basic dXNlcjpwYXNz",
			},
		});

		expect(formatted).not.toBeNull();
		expect(formatted).toContain("https://api.example.com/hook");
		expect(formatted).toContain("application/json");
		expect(formatted).not.toContain("super-secret-token");
		expect(formatted).not.toContain("sk-12345");
		expect(formatted).not.toContain("hunter2");
		expect(formatted).not.toContain("dXNlcjpwYXNz");
		expect(formatted).toContain("[REDACTED]");
	});

	it("truncates oversized strings and large payloads", () => {
		const longBody = "x".repeat(800);
		const single = formatStepSnapshot({ body: longBody });
		expect(single).toContain("… (800 chars)");
		expect(single).not.toContain("x".repeat(600));

		const largePayload: Record<string, string> = {};
		for (let i = 0; i < 40; i++) {
			largePayload[`field_${i}`] = "a".repeat(100);
		}
		const truncated = formatStepSnapshot(largePayload);
		expect(truncated).toContain("… (truncated)");
	});
});

describe("formatStepError", () => {
	it("redacts echoed credentials and truncates oversized upstream error bodies", () => {
		const err = formatStepError(
			'call_api: unexpected status 401: {"token":"secret-abc"} Bearer top-secret-xyz',
		);
		expect(err).not.toContain("secret-abc");
		expect(err).not.toContain("top-secret-xyz");
		expect(err).toContain("[REDACTED]");

		const huge = formatStepError(`call_api: unexpected status 500: ${"e".repeat(1500)}`);
		expect(huge).toContain("… (truncated)");
		expect(huge?.length).toBeLessThan(1100);
	});
});

describe("AutomationRunHistoryPanel step details", () => {
	it("shows error, sanitized input/output, and skip reason for expanded run steps", async () => {
		const steps: AutomationRunStep[] = [
			makeStep({
				id: "step-ok",
				node_id: "node-call-ok",
				status: "completed",
				input_snapshot: {
					url: "https://api.example.com/ok",
					headers: { Authorization: "Bearer secret-123" },
				},
				output_snapshot: { status: 200, body: { ok: true } },
				executed_at: "2026-12-08T10:00:01Z",
			}),
			makeStep({
				id: "step-fail",
				node_id: "node-call-fail",
				status: "failed",
				error: "HTTP 502 Bad Gateway",
				output_snapshot: { status: 502 },
				executed_at: "2026-12-08T10:00:02Z",
			}),
			makeStep({
				id: "step-skip",
				node_id: "node-skip",
				status: "skipped",
				output_snapshot: { applied: false },
				executed_at: "2026-12-08T10:00:03Z",
			}),
		];
		listRunStepsMock.mockResolvedValue(steps);

		render(
			<AutomationRunHistoryPanel
				projectId="proj-1"
				automationId="auto-1"
				runs={[makeRun()]}
				pagination={{
					hasMore: false,
					isLoadingMore: false,
					onLoadMore: vi.fn(),
				}}
				nodeLabel={(id) => `Label:${id}`}
			/>,
			{ wrapper },
		);

		// Expand the run
		fireEvent.click(screen.getByRole("button"));

		// Failed step is auto-expanded so its error is immediately visible
		expect(await screen.findByText("HTTP 502 Bad Gateway")).toBeInTheDocument();

		// Completed step details expand on click and redact sensitive fields
		const okStepRow = screen.getByTestId("run-step-step-ok");
		const okToggle = okStepRow.querySelector("button") as HTMLButtonElement;
		expect(okStepRow.textContent).not.toContain("https://api.example.com/ok");
		fireEvent.click(okToggle);
		expect(okStepRow.textContent).toContain("https://api.example.com/ok");
		expect(okStepRow.textContent).toContain("[REDACTED]");
		expect(okStepRow.textContent).not.toContain("secret-123");
		expect(okStepRow.textContent).toContain('"status": 200');

		// Skipped step with backend {"applied": false} shows its skip explanation when expanded
		const skipStepRow = screen.getByTestId("run-step-step-skip");
		fireEvent.click(skipStepRow.querySelector("button") as HTMLButtonElement);
		expect(skipStepRow.textContent).toContain("Skipped (already applied)");

		// Step toggle buttons preserve the visible step label as their accessible name
		expect(
			screen.getByRole("button", { name: "Label:node-call-ok" }),
		).toBeInTheDocument();
	});
});
