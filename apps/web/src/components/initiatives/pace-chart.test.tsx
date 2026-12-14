import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Initiative, InitiativeMetric } from "@/lib/initiative-api";
import { PaceChart } from "./pace-chart";

const patch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get: vi.fn(), patch } },
}));

const metric: InitiativeMetric = {
	name: "Reply rate",
	unit: "%",
	baseline: 8,
	current: 11,
	target: 15,
	updated_at: null,
	progress: 3 / 7,
};

function renderChart(value: InitiativeMetric) {
	const initiative = {
		id: "i1",
		status: "active",
		start_date: null,
		target_date: null,
		metric: value,
		work: { total: 0, done: 0, partial: false, projects: [] },
	} as unknown as Initiative;
	render(
		<QueryClientProvider client={new QueryClient()}>
			<PaceChart initiative={initiative} canWrite />
		</QueryClientProvider>,
	);
}

const type = (name: string, value: string) =>
	fireEvent.change(screen.getByRole("spinbutton", { name }), {
		target: { value },
	});

describe("PaceChart: editing the metric in place", () => {
	beforeEach(() => {
		patch.mockReset().mockResolvedValue({ data: { data: {} } });
	});

	it("saves the definition without touching an unchanged reading", async () => {
		renderChart(metric);
		fireEvent.click(screen.getByRole("button", { name: "Edit metric" }));
		type("Target", "20");
		fireEvent.click(screen.getByRole("button", { name: "Save" }));
		await waitFor(() =>
			expect(patch).toHaveBeenCalledWith("/initiatives/i1", {
				metric: { name: "Reply rate", unit: "%", baseline: 8, target: 20 },
			}),
		);
	});

	it("defines a metric where there is none", async () => {
		renderChart({
			name: null,
			unit: null,
			baseline: null,
			current: null,
			target: null,
			updated_at: null,
			progress: null,
		});
		fireEvent.click(screen.getByRole("button", { name: "Set a metric" }));
		fireEvent.change(screen.getByRole("textbox", { name: "Metric" }), {
			target: { value: "Signups" },
		});
		type("Baseline", "0");
		type("Current", "5");
		type("Target", "50");
		fireEvent.click(screen.getByRole("button", { name: "Save" }));
		await waitFor(() =>
			expect(patch).toHaveBeenCalledWith("/initiatives/i1", {
				metric: {
					name: "Signups",
					unit: null,
					baseline: 0,
					target: 50,
					current: 5,
				},
			}),
		);
	});
});
