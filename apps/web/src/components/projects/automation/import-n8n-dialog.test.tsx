import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithQueries } from "@/test/render-with-queries";

const api = vi.hoisted(() => ({
	previewN8nWorkflow: vi.fn(),
	applyN8nWorkflow: vi.fn(),
}));

vi.mock("@/lib/config-bundle-api", () => ({
	CONFIG_BUNDLE_MAX_FILE_BYTES: 1 << 20,
	previewN8nWorkflow: api.previewN8nWorkflow,
	applyN8nWorkflow: api.applyN8nWorkflow,
}));

vi.mock("@tanstack/react-router", () => ({
	Link: ({ children }: { children: React.ReactNode }) => (
		<a href="/projects/proj-1/automation/auto-1">{children}</a>
	),
}));

import { ImportN8nDialog } from "./import-n8n-dialog";

const PREVIEW = {
	can_apply: true,
	name: "Nightly ping",
	name_conflict: false,
	nodes: [
		{
			key: "node-1",
			name: "Every night",
			source_type: "n8n-nodes-base.scheduleTrigger",
			kind: "trigger",
			type: "cron",
		},
		{
			key: "node-2",
			name: "Ping",
			source_type: "n8n-nodes-base.httpRequest",
			kind: "action",
			type: "call_api",
		},
	],
	edges: [{ from: "node-1", to: "node-2" }],
	warnings: [{ node: "Ping", message: "review its address" }],
	secrets_required: ["Ping: header Authorization"],
};

async function chooseFile(content = '{"nodes":[]}') {
	const user = userEvent.setup();
	const onOpenChange = vi.fn();
	renderWithQueries(
		<ImportN8nDialog projectId="proj-1" open onOpenChange={onOpenChange} />,
	);
	await user.upload(
		screen.getByLabelText("n8n workflow file"),
		new File([content], "workflow.json", { type: "application/json" }),
	);
	return user;
}

const importButton = () => screen.getByRole("button", { name: "Import" });

describe("ImportN8nDialog", () => {
	beforeEach(() => vi.resetAllMocks());

	it("previews the file, then imports it and links to the automation", async () => {
		api.previewN8nWorkflow.mockResolvedValue(PREVIEW);
		api.applyN8nWorkflow.mockResolvedValue({
			agents: null,
			automations: [{ id: "auto-1", name: "Nightly ping" }],
			secrets_required: PREVIEW.secrets_required,
		});
		const user = await chooseFile('{"nodes":[1]}');

		expect(await screen.findByText("Cron schedule")).toBeInTheDocument();
		expect(screen.getByText("Call API")).toBeInTheDocument();
		expect(screen.getByText("→ Ping")).toBeInTheDocument();
		expect(screen.getByText("Ping: review its address")).toBeInTheDocument();
		expect(api.applyN8nWorkflow).not.toHaveBeenCalled();

		await user.click(importButton());
		expect(await screen.findByText("Open automation")).toBeInTheDocument();
		expect(screen.getByText("Ping: header Authorization")).toBeInTheDocument();
		expect(api.applyN8nWorkflow).toHaveBeenCalledWith("proj-1", {
			workflow: '{"nodes":[1]}',
			name: "Nightly ping",
		});
	});

	it("shows what is not supported and does not allow the import", async () => {
		api.previewN8nWorkflow.mockResolvedValue({
			...PREVIEW,
			can_apply: false,
			nodes: [
				PREVIEW.nodes[0],
				{ key: "node-2", name: "Ping", source_type: "n8n-nodes-base.slack" },
			],
			edges: null,
			unsupported: [{ node: "Ping", message: "no equivalent" }],
		});
		await chooseFile();

		expect(await screen.findByText("Ping: no equivalent")).toBeInTheDocument();
		expect(screen.getByText("Not supported")).toBeInTheDocument();
		expect(importButton()).toBeDisabled();
	});

	it("asks for another name when the name is taken", async () => {
		api.previewN8nWorkflow.mockResolvedValue({
			...PREVIEW,
			can_apply: false,
			name_conflict: true,
		});
		const user = await chooseFile();

		expect(
			await screen.findByText(/“Nightly ping” already exists/),
		).toBeInTheDocument();
		expect(importButton()).toBeDisabled();

		const name = screen.getByLabelText("Automation name");
		await user.clear(name);
		expect(importButton()).toBeDisabled();
		await user.type(name, "Ping 2");
		expect(screen.queryByText(/already exists/)).not.toBeInTheDocument();
		await user.click(importButton());
		await waitFor(() =>
			expect(api.applyN8nWorkflow).toHaveBeenCalledWith("proj-1", {
				workflow: '{"nodes":[]}',
				name: "Ping 2",
			}),
		);
	});

	it("rejects a file over the size limit without sending it", async () => {
		await chooseFile("a".repeat((1 << 20) + 1));
		expect(
			await screen.findByText("The file is larger than 1 MB."),
		).toBeInTheDocument();
		expect(api.previewN8nWorkflow).not.toHaveBeenCalled();
	});

	it("shows why a file could not be read", async () => {
		api.previewN8nWorkflow.mockRejectedValue(new Error("boom"));
		await chooseFile("not json");
		expect(
			await screen.findByText(
				"Could not validate the bundle. Please try again.",
			),
		).toBeInTheDocument();
		expect(importButton()).toBeDisabled();
	});
});
