import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import {
	type AutomationRun,
	type AutomationRunStep,
	automationRunStepsQueryOptions,
} from "@/lib/automation-api";
import {
	AutomationRunHistoryPanel,
	formatStepSnapshot,
	redactStepSnapshot,
	STEP_SNAPSHOT_CHARACTER_LIMIT,
} from "./automation-run-history-panel";

const executedAt = new Date().toISOString();

const run: AutomationRun = {
	id: "r1",
	automation_id: "a1",
	trigger_node_id: "trigger",
	task_id: null,
	status: "failed",
	started_at: executedAt,
	finished_at: executedAt,
};

const failedStep: AutomationRunStep = {
	id: "s1",
	run_id: "r1",
	node_id: "call-api",
	status: "failed",
	input_snapshot: {
		url: "https://example.test/hook",
		headers: { Authorization: "placeholder-input-value" },
	},
	output_snapshot: null,
	error: "request failed: 503 Service Unavailable",
	executed_at: executedAt,
};

const completedStep: AutomationRunStep = {
	id: "s2",
	run_id: "r1",
	node_id: "update-task",
	status: "completed",
	input_snapshot: null,
	output_snapshot: {
		status: 200,
		body: "ok",
		api_key: "placeholder-output-value",
	},
	executed_at: executedAt,
};

async function renderExpandedRun(steps: AutomationRunStep[]) {
	const queryClient = new QueryClient({
		defaultOptions: {
			queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
		},
	});
	queryClient.setQueryData(
		automationRunStepsQueryOptions("p1", "a1", "r1").queryKey,
		steps,
	);
	render(
		<QueryClientProvider client={queryClient}>
			<AutomationRunHistoryPanel
				projectId="p1"
				automationId="a1"
				runs={[run]}
				pagination={{
					hasMore: false,
					isLoadingMore: false,
					onLoadMore: vi.fn(),
				}}
				nodeLabel={(nodeId) => `Node ${nodeId}`}
			/>
		</QueryClientProvider>,
	);
	await userEvent.click(screen.getByRole("button", { name: /Failed/ }));
}

describe("AutomationRunHistoryPanel step details", () => {
	it("shows the error message and execution time of a failed step", async () => {
		await renderExpandedRun([failedStep]);

		expect(
			screen.getByText("request failed: 503 Service Unavailable"),
		).toBeInTheDocument();
		const time = screen.getByText(/^Ran /);
		expect(time.tagName).toBe("TIME");
		expect(time).toHaveAttribute("dateTime", executedAt);
	});

	it("shows the output of a completed step with secret-looking keys redacted", async () => {
		await renderExpandedRun([completedStep]);

		await userEvent.click(screen.getByText("Output"));
		const output = screen.getByText(/"status": 200/);
		expect(output).toHaveTextContent('"api_key": "[redacted]"');
		expect(output).not.toHaveTextContent("placeholder-output-value");
		expect(screen.queryByText("Input")).not.toBeInTheDocument();
	});

	it("redacts headers inside the input of a failed step", async () => {
		await renderExpandedRun([failedStep]);

		await userEvent.click(screen.getByText("Input"));
		const input = screen.getByText(/example\.test\/hook/);
		expect(input).toHaveTextContent('"Authorization": "[redacted]"');
		expect(input).not.toHaveTextContent("placeholder-input-value");
	});
});

describe("formatStepSnapshot", () => {
	it("redacts sensitive keys at any depth, including inside arrays", () => {
		expect(
			redactStepSnapshot({
				items: [{ password: "placeholder", name: "n" }],
				nested: { refresh_token: "placeholder", count: 1 },
			}),
		).toEqual({
			items: [{ password: "[redacted]", name: "n" }],
			nested: { refresh_token: "[redacted]", count: 1 },
		});
	});

	it("truncates long snapshots and says so", () => {
		const { text, truncated } = formatStepSnapshot({
			body: "x".repeat(STEP_SNAPSHOT_CHARACTER_LIMIT * 2),
		});
		expect(truncated).toBe(true);
		expect(text.length).toBe(STEP_SNAPSHOT_CHARACTER_LIMIT + 1);
	});

	it("keeps short snapshots whole", () => {
		const { text, truncated } = formatStepSnapshot({ status: 200 });
		expect(truncated).toBe(false);
		expect(JSON.parse(text)).toEqual({ status: 200 });
	});
});
