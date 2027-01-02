import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithQueries } from "@/test/render-with-queries";

const api = vi.hoisted(() => ({
	previewConfigBundle: vi.fn(),
	applyConfigBundle: vi.fn(),
}));

vi.mock("@/lib/config-bundle-api", () => ({
	CONFIG_BUNDLE_MAX_FILE_BYTES: 1 << 20,
	previewConfigBundle: api.previewConfigBundle,
	applyConfigBundle: api.applyConfigBundle,
}));

vi.mock("./project-role-picker", () => ({
	ProjectRolePicker: ({
		label,
		onChange,
	}: {
		label: string;
		onChange: (ids: string[]) => void;
	}) => (
		<button type="button" onClick={() => onChange(["role-1"])}>
			{label}
		</button>
	),
}));

vi.mock("@/components/projects/environments/environment-folder-select", () => ({
	DefaultEnvironmentSelect: ({
		value,
		required,
		onChange,
	}: {
		value: string;
		required?: boolean;
		onChange: (id: string) => void;
	}) => (
		<button
			type="button"
			data-required={String(!!required)}
			onClick={() => onChange("env-1")}
		>
			{value || "Pick environment"}
		</button>
	),
}));

vi.mock("@tanstack/react-router", () => ({
	Link: ({ children }: { children: React.ReactNode }) => (
		<a href="/projects/proj-1/agents/agent-1">{children}</a>
	),
}));

import { ImportBundleDialog } from "./import-bundle-dialog";

const BUNDLE = {
	schema: "paca.config/v1",
	resources: [
		{
			key: "agent/reviewer",
			kind: "agent",
			spec: {
				name: "Reviewer",
				handle: "reviewer",
				agent_type: "provider_cli",
				cli_provider: "claude-code",
			},
		},
	],
	secrets_required: ["agent/reviewer:API_KEY"],
};
const BUNDLE_TEXT = JSON.stringify(BUNDLE);

function uploadBundle() {
	const file = new File([BUNDLE_TEXT], "bundle.json", {
		type: "application/json",
	});
	return userEvent.upload(
		screen.getByLabelText("Bundle file") as HTMLInputElement,
		file,
	);
}

describe("ImportBundleDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("previews a bundle, lets a conflict be renamed, and applies it", async () => {
		const user = userEvent.setup();
		const onOpenChange = vi.fn();
		api.previewConfigBundle
			.mockResolvedValueOnce({
				can_apply: false,
				resources: [
					{
						key: "agent/reviewer",
						handle: "reviewer",
						action: "create",
						handle_conflict: true,
					},
				],
				secrets_required: ["agent/reviewer:API_KEY"],
			})
			.mockResolvedValueOnce({
				can_apply: true,
				resources: [
					{
						key: "agent/reviewer",
						handle: "reviewer-copy",
						action: "create",
						handle_conflict: false,
					},
				],
				secrets_required: ["agent/reviewer:API_KEY"],
			});
		api.applyConfigBundle.mockResolvedValue({
			agents: [{ id: "agent-1", handle: "reviewer-copy", name: "Reviewer" }],
			secrets_required: ["agent/reviewer:API_KEY"],
			llm_key_required: [],
		});

		renderWithQueries(
			<ImportBundleDialog
				projectId="proj-1"
				open
				onOpenChange={onOpenChange}
			/>,
		);

		await uploadBundle();
		const previewButton = screen.getByRole("button", { name: "Preview" });
		expect(previewButton).toBeDisabled();

		await user.click(screen.getByRole("button", { name: "Project role" }));
		await user.click(screen.getByRole("button", { name: "Pick environment" }));
		expect(previewButton).toBeEnabled();

		await user.click(previewButton);
		await waitFor(() =>
			expect(api.previewConfigBundle).toHaveBeenCalledWith("proj-1", {
				bundle: BUNDLE_TEXT,
				role_ids: ["role-1"],
				default_environment_id: "env-1",
			}),
		);
		expect(
			await screen.findByText("Handle “reviewer” already exists."),
		).toBeInTheDocument();

		await user.type(screen.getByLabelText("New handle"), "reviewer-copy");
		expect(
			screen.getByText("Options changed. Preview again to apply."),
		).toBeInTheDocument();

		await user.click(screen.getByRole("button", { name: "Preview again" }));
		await waitFor(() =>
			expect(api.previewConfigBundle).toHaveBeenLastCalledWith("proj-1", {
				bundle: BUNDLE_TEXT,
				handle_overrides: { reviewer: "reviewer-copy" },
				role_ids: ["role-1"],
				default_environment_id: "env-1",
			}),
		);

		const applyButton = screen.getByRole("button", { name: "Apply" });
		expect(applyButton).toBeEnabled();
		await user.click(applyButton);
		await waitFor(() =>
			expect(api.applyConfigBundle).toHaveBeenCalledWith("proj-1", {
				bundle: BUNDLE_TEXT,
				handle_overrides: { reviewer: "reviewer-copy" },
				role_ids: ["role-1"],
				default_environment_id: "env-1",
			}),
		);

		expect(await screen.findByText("Bundle imported")).toBeInTheDocument();
		expect(screen.getByText("Agents created: 1")).toBeInTheDocument();
		expect(screen.getByText("agent/reviewer:API_KEY")).toBeInTheDocument();
		expect(
			screen.getByText(/Open the agent to enter them/),
		).toBeInTheDocument();

		await user.click(screen.getByRole("button", { name: "Done" }));
		expect(onOpenChange).toHaveBeenCalledWith(false);
	});

	it("shows preview errors when the API returns null resources", async () => {
		const user = userEvent.setup();
		api.previewConfigBundle.mockResolvedValue({
			can_apply: false,
			resources: null,
			errors: ["schema: unsupported"],
		});
		renderWithQueries(
			<ImportBundleDialog projectId="proj-1" open onOpenChange={() => {}} />,
		);

		await uploadBundle();
		await user.click(screen.getByRole("button", { name: "Project role" }));
		await user.click(screen.getByRole("button", { name: "Pick environment" }));
		await user.click(screen.getByRole("button", { name: "Preview" }));

		expect(await screen.findByText("schema: unsupported")).toBeInTheDocument();
	});

	it("rejects a file that is not a JSON bundle", async () => {
		const user = userEvent.setup();
		renderWithQueries(
			<ImportBundleDialog projectId="proj-1" open onOpenChange={() => {}} />,
		);

		await user.upload(
			screen.getByLabelText("Bundle file") as HTMLInputElement,
			new File(["not json"], "bad.json", { type: "application/json" }),
		);

		expect(
			await screen.findByText("This file is not a valid configuration bundle."),
		).toBeInTheDocument();
	});
});
