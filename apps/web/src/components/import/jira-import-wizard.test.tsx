import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { previewJiraImport, startJiraImport, permissions } = vi.hoisted(() => ({
	previewJiraImport: vi.fn(),
	startJiraImport: vi.fn(),
	permissions: new Set<string>(),
}));
vi.mock("@/lib/import-api", async () => ({
	...(await vi.importActual<typeof import("@/lib/import-api")>(
		"@/lib/import-api",
	)),
	previewJiraImport,
	startJiraImport,
}));
vi.mock("@/hooks/use-permissions", () => ({
	usePermissions: () => ({
		hasPermission: (a: string) => permissions.has(a),
		isLoading: false,
	}),
}));

import type { JiraPreview } from "@/lib/import-api";
import { JiraImportWizard } from "./jira-import-wizard";

const preview: JiraPreview = {
	site: "acme.atlassian.net",
	key: "OPS",
	name: "Operations",
	description: "Ops work",
	issue_types: ["Epic", "Story", "Task"],
	statuses: ["To Do", "In Review", "Done"],
	suggested_prefix: "OPS",
	people: [
		{
			account_id: "acc-ana",
			name: "Ana Pop",
			email: "ana@example.com",
			user_id: "u-ana",
			user_name: "Ana",
		},
		{ account_id: "acc-bo", name: "Bo Li" },
	],
	people_unavailable: false,
	people_truncated: false,
};

const apiError = (status: number, code: string) => ({
	response: { status, data: { error_code: code } },
});

function renderWizard() {
	const onStarted = vi.fn();
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<JiraImportWizard onStarted={onStarted} />
		</QueryClientProvider>,
	);
	return { onStarted, user: userEvent.setup() };
}

async function connect(user: ReturnType<typeof userEvent.setup>) {
	await user.type(screen.getByLabelText("Jira site"), " acme ");
	await user.type(
		screen.getByLabelText("Atlassian account email"),
		"ana@example.com",
	);
	await user.type(screen.getByLabelText("API token"), "secret-token");
	await user.type(screen.getByLabelText("Jira project key"), "ops");
	await user.click(screen.getByRole("button", { name: "Continue" }));
}

beforeEach(() => {
	vi.resetAllMocks();
	permissions.clear();
});
afterEach(cleanup);

describe("JiraImportWizard", () => {
	it("previews, matches people and starts the import", async () => {
		previewJiraImport.mockResolvedValue(preview);
		startJiraImport.mockResolvedValue({ id: "imp-1", project_id: "p-1" });
		const { onStarted, user } = renderWizard();

		expect(screen.getByRole("button", { name: "Continue" })).toBeDisabled();
		await connect(user);
		expect(previewJiraImport).toHaveBeenCalledWith({
			site: "acme",
			email: "ana@example.com",
			api_token: "secret-token",
			project_key: "OPS",
		});

		expect(await screen.findByText("In Review")).toBeVisible();
		expect(screen.getByLabelText("Project name")).toHaveValue("Operations");
		const prefix = screen.getByLabelText("Task prefix");
		expect(prefix).toHaveValue("OPS");
		await user.clear(prefix);
		await user.type(prefix, "ops-2");
		expect(prefix).toHaveValue("OPS2");
		await user.click(screen.getByRole("button", { name: "Continue" }));

		expect(await screen.findByText("1 of 2 matched")).toBeVisible();
		const ana = screen.getByText("Ana Pop").closest("li") as HTMLElement;
		expect(within(ana).getByText("Ana")).toBeVisible();
		expect(within(ana).getByText("Matched by email address")).toBeVisible();
		const bo = screen.getByText("Bo Li").closest("li") as HTMLElement;
		expect(within(bo).getByText("Email address hidden")).toBeVisible();
		expect(within(bo).getByText("Not matched")).toBeVisible();
		// Without users:read there is nothing to choose from.
		expect(
			screen.getByText(
				"You can't list Paca users, so people are matched by email address only.",
			),
		).toBeVisible();

		await user.click(screen.getByRole("button", { name: "Start import" }));
		expect(startJiraImport).toHaveBeenCalledWith({
			site: "acme",
			email: "ana@example.com",
			api_token: "secret-token",
			project_key: "OPS",
			name: "Operations",
			task_id_prefix: "OPS2",
			people: {},
		});
		expect(onStarted).toHaveBeenCalledWith({ id: "imp-1", project_id: "p-1" });
	});

	it("explains a refused connection and stays on the first step", async () => {
		previewJiraImport.mockRejectedValue(
			apiError(422, "IMPORT_SOURCE_UNAUTHORIZED"),
		);
		const { user } = renderWizard();
		await connect(user);
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Jira didn't accept this email address and API token",
		);
		expect(screen.getByLabelText("API token")).toHaveValue("secret-token");
	});

	it("goes back to the project step when the prefix is taken", async () => {
		previewJiraImport.mockResolvedValue(preview);
		startJiraImport.mockRejectedValue(apiError(409, "PROJECT_PREFIX_TAKEN"));
		const { onStarted, user } = renderWizard();
		await connect(user);
		await user.click(await screen.findByRole("button", { name: "Continue" }));
		await user.click(
			await screen.findByRole("button", { name: "Start import" }),
		);
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Another project already uses this prefix.",
		);
		expect(screen.getByLabelText("Task prefix")).toHaveValue("OPS");
		expect(onStarted).not.toHaveBeenCalled();
	});

	it("says when Jira won't list the project's people", async () => {
		previewJiraImport.mockResolvedValue({
			...preview,
			people: [],
			people_unavailable: true,
		});
		permissions.add("users:read");
		const { user } = renderWizard();
		await connect(user);
		await user.click(await screen.findByRole("button", { name: "Continue" }));
		expect(
			await screen.findByText(/Jira didn't list the project's people/),
		).toBeVisible();
	});

	it("offers a user picker to those who can list users", async () => {
		previewJiraImport.mockResolvedValue(preview);
		permissions.add("users:read");
		const { user } = renderWizard();
		await connect(user);
		await user.click(await screen.findByRole("button", { name: "Continue" }));
		expect(
			await screen.findByRole("button", { name: "Paca user for Bo Li" }),
		).toHaveTextContent("Not matched");
		expect(
			screen.getByRole("button", { name: "Paca user for Ana Pop" }),
		).toHaveTextContent("Ana");
	});
});
