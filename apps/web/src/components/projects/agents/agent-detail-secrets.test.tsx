// The secret values of an agent: the env and headers of its MCP servers, and
// its own environment variables. The API never returns a value: it sends `***`
// for each one and keeps what is stored when it gets `***` back.

import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

const http = vi.hoisted(() => ({
	get: vi.fn(),
	post: vi.fn(),
	patch: vi.fn(),
}));

vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: http },
	onTokenRefreshed: () => () => {},
}));
vi.mock("./agent-detail-header", () => ({ AgentDetailHeader: () => null }));

import {
	type Agent,
	type AgentEnvVar,
	type AgentMCPServer,
	agentEnvVarsQueryOptions,
	agentMCPServersQueryOptions,
	agentQueryOptions,
	globalAgentEnvVarsQueryOptions,
	globalAgentMCPServersQueryOptions,
	globalAgentQueryOptions,
} from "@/lib/agent-api";
import {
	type MyProjectAccess,
	myProjectAccessQueryOptions,
} from "@/lib/project-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { AgentDetailView } from "./agent-detail";

const P = "p1";
const A = "a1";

const AGENT = {
	id: A,
	name: "Release Bot",
	description: "",
	agent_type: "llm",
	llm_provider: "anthropic",
	llm_model: "some-model",
	llm_base_url: "https://llm.example",
	system_prompt: "",
	git_committer_name: "",
	git_committer_email: "",
	parallelism_limit: 1,
};

const STDIO = {
	id: "s1",
	server_name: "tracker",
	transport: "stdio",
	command: "npx",
	args: ["-y", "tracker-mcp"],
	env: { API_TOKEN: "***", REGION: "***" },
	headers: {},
	is_enabled: true,
} as unknown as AgentMCPServer;

const HTTP = {
	id: "s2",
	server_name: "search",
	transport: "http",
	url: "https://search.example/mcp",
	args: [],
	env: {},
	headers: { Authorization: "***" },
	is_enabled: true,
} as unknown as AgentMCPServer;

const ENV_VAR = { id: "v1", agent_id: A, key: "GITHUB_TOKEN", value: "***" };

/** The servers the API has now; a test changes them while a dialog is open. */
let stored: AgentMCPServer[] = [];
const serverList = () => ({ data: { data: { items: stored } } });

function openTab(
	tab: "mcp-servers" | "env-vars",
	servers: AgentMCPServer[],
	{ global = false }: { global?: boolean } = {},
) {
	window.location.hash = tab;
	stored = servers;
	const { client, rerender } = renderWithQueries(<div />, {
		permissions: global ? ["agents:read", "agents:write"] : [],
	});
	const envVars = [ENV_VAR] as AgentEnvVar[];
	if (global) {
		const agent = { ...AGENT, project_id: "", agent_scope: "global" };
		client.setQueryData(
			globalAgentQueryOptions(A).queryKey,
			agent as unknown as Agent,
		);
		client.setQueryData(globalAgentMCPServersQueryOptions(A).queryKey, servers);
		client.setQueryData(globalAgentEnvVarsQueryOptions(A).queryKey, envVars);
		rerender(<AgentDetailView agentId={A} />);
		return;
	}
	client.setQueryData(myProjectAccessQueryOptions(P).queryKey, {
		actions: ["agents:read", "agents:write"],
	} as MyProjectAccess);
	const agent = { ...AGENT, project_id: P, agent_scope: "project" };
	client.setQueryData(
		agentQueryOptions(P, A).queryKey,
		agent as unknown as Agent,
	);
	client.setQueryData(agentMCPServersQueryOptions(P, A).queryKey, servers);
	client.setQueryData(agentEnvVarsQueryOptions(P, A).queryKey, envVars);
	rerender(<AgentDetailView projectId={P} agentId={A} />);
}

async function openEditServer(
	server: AgentMCPServer,
	opts?: { global?: boolean },
) {
	const user = userEvent.setup();
	openTab("mcp-servers", [server], opts);
	await user.click(
		screen.getByRole("button", { name: `Edit ${server.server_name}` }),
	);
	const dialog = within(
		await screen.findByRole("dialog", { name: "Edit MCP Server" }),
	);
	const save = dialog.getByRole("button", { name: "Save changes" });
	return { user, dialog, save };
}

const serverUrl = (id: string) =>
	`/projects/${P}/agents/${A}/mcp-servers/${id}`;

beforeEach(() => {
	vi.resetAllMocks();
	// Everything else these tests read is seeded, so other requests stay pending.
	http.get.mockImplementation((url: string) =>
		url.endsWith("/mcp-servers")
			? Promise.resolve(serverList())
			: new Promise(() => {}),
	);
	http.post.mockResolvedValue({ data: { data: {} } });
	http.patch.mockResolvedValue({ data: { data: {} } });
});

describe("Editing an MCP server", () => {
	it("shows saved names with empty, masked fields and a name and transport that cannot be edited", async () => {
		const { dialog, save } = await openEditServer(STDIO);

		const token = dialog.getByLabelText("Value of API_TOKEN");
		expect(token).toHaveValue("");
		expect(token).toHaveAttribute("type", "password");
		expect(dialog.queryByDisplayValue("***")).not.toBeInTheDocument();
		expect(dialog.getByText("tracker")).toBeInTheDocument();
		expect(dialog.queryByDisplayValue("tracker")).not.toBeInTheDocument();
		expect(dialog.getByText("stdio")).toBeInTheDocument();
		expect(save).toBeDisabled();
	});

	it("replaces the value that was typed and keeps the others with ***", async () => {
		const { user, dialog, save } = await openEditServer(STDIO);

		await user.type(dialog.getByLabelText("Value of REGION"), "eu-west");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s1"), {
				env: { API_TOKEN: "***", REGION: "eu-west" },
			}),
		);
		await waitFor(() =>
			expect(
				screen.queryByRole("dialog", { name: "Edit MCP Server" }),
			).not.toBeInTheDocument(),
		);
	});

	it("drops a removed name", async () => {
		const { user, dialog, save } = await openEditServer(STDIO);

		await user.click(dialog.getByRole("button", { name: "Remove REGION" }));
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s1"), {
				env: { API_TOKEN: "***" },
			}),
		);
	});

	it("adds a name with its value", async () => {
		const { user, dialog, save } = await openEditServer(STDIO);

		await user.click(dialog.getByRole("button", { name: "Add variable" }));
		await user.type(dialog.getByLabelText("Name"), "WORKSPACE");
		expect(save).toBeDisabled();
		await user.type(dialog.getByLabelText("Value of WORKSPACE"), "acme");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s1"), {
				env: { API_TOKEN: "***", REGION: "***", WORKSPACE: "acme" },
			}),
		);
	});

	it("sends a saved name exactly as it is stored, spaces included", async () => {
		const server = { ...STDIO, env: { " API_TOKEN": "***", REGION: "***" } };
		const { user, dialog, save } = await openEditServer(server);

		await user.type(dialog.getByLabelText("Value of REGION"), "eu");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s1"), {
				env: { " API_TOKEN": "***", REGION: "eu" },
			}),
		);
	});

	it("keeps a name that was added elsewhere while the dialog was open", async () => {
		const { user, dialog, save } = await openEditServer(STDIO);
		stored = [{ ...STDIO, env: { ...STDIO.env, ADDED_ELSEWHERE: "***" } }];

		await user.click(dialog.getByRole("button", { name: "Remove API_TOKEN" }));
		await user.type(dialog.getByLabelText("Value of REGION"), "eu");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s1"), {
				env: { REGION: "eu", ADDED_ELSEWHERE: "***" },
			}),
		);
	});

	it("leaves out an untouched name that was removed elsewhere", async () => {
		const { user, dialog, save } = await openEditServer(STDIO);
		stored = [{ ...STDIO, env: { REGION: "***" } }];

		await user.type(dialog.getByLabelText("Value of REGION"), "eu");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s1"), {
				env: { REGION: "eu" },
			}),
		);
	});

	it("closes only once the list has the saved server", async () => {
		const { user, dialog, save } = await openEditServer(STDIO);
		await user.type(dialog.getByLabelText("Command"), "-next");
		let listArrives = (_list: unknown) => {};
		http.get.mockReturnValue(
			new Promise((resolve) => {
				listArrives = resolve;
			}),
		);
		await user.click(save);

		await waitFor(() => expect(http.patch).toHaveBeenCalled());
		await waitFor(() => expect(http.get).toHaveBeenCalled());
		expect(
			screen.getByRole("dialog", { name: "Edit MCP Server" }),
		).toBeInTheDocument();

		stored = [{ ...STDIO, command: "npx-next" }];
		listArrives(serverList());
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		expect(screen.getByText(/npx-next/)).toBeInTheDocument();
	});

	it("lists the variables an HTTP server got from a bundle and sends only the map that was edited", async () => {
		const server = { ...HTTP, env: { TENANT: "***" } };
		const { user, dialog, save } = await openEditServer(server);
		expect(dialog.getByLabelText("Value of Authorization")).toBeInTheDocument();

		await user.type(dialog.getByLabelText("Value of TENANT"), "acme");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s2"), {
				env: { TENANT: "acme" },
			}),
		);
	});

	it("does not ask for an HTTP server's variables again when only the URL changes", async () => {
		const server = { ...HTTP, headers: {}, env: { TENANT: "***" } };
		const { user, dialog } = await openEditServer(server);

		await user.type(dialog.getByLabelText("URL"), "/v2");

		expect(
			dialog.queryByText(/must be entered again or removed/),
		).not.toBeInTheDocument();
	});

	it("does not save the same name twice", async () => {
		const { user, dialog, save } = await openEditServer(STDIO);

		await user.click(dialog.getByRole("button", { name: "Add variable" }));
		await user.type(dialog.getByLabelText("Name"), "REGION");
		await user.type(dialog.getAllByLabelText("Value of REGION")[1], "eu");

		expect(
			dialog.getByText("REGION is listed more than once."),
		).toBeInTheDocument();
		expect(save).toBeDisabled();
	});

	it("leaves arguments with spaces alone when something else is edited", async () => {
		const server = { ...STDIO, args: ["-c", "echo hello world"] };
		const { user, dialog, save } = await openEditServer(server);

		await user.type(dialog.getByLabelText("Value of REGION"), "eu");
		await user.click(save);

		await waitFor(() => expect(http.patch).toHaveBeenCalled());
		expect(http.patch.mock.calls[0][1]).not.toHaveProperty("args");
	});

	it("edits arguments one per line, so spaces inside one survive", async () => {
		const server = { ...STDIO, env: {}, args: ["-c", "echo hello world"] };
		const { user, dialog, save } = await openEditServer(server);

		const args = dialog.getByLabelText(/^Args/);
		expect(args).toHaveValue("-c\necho hello world");
		await user.type(args, "\n--verbose\n");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s1"), {
				args: ["-c", "echo hello world", "--verbose"],
			}),
		);
	});

	it("needs a command", async () => {
		const { user, dialog, save } = await openEditServer(STDIO);

		await user.clear(dialog.getByLabelText("Command"));
		expect(save).toBeDisabled();
	});

	it("asks for the values again before a changed URL is saved", async () => {
		const warning = /must be entered again or removed/;
		const { user, dialog, save } = await openEditServer(HTTP);
		expect(dialog.queryByText(warning)).not.toBeInTheDocument();

		await user.clear(dialog.getByLabelText("URL"));
		await user.type(dialog.getByLabelText("URL"), "https://new.example/mcp");
		expect(dialog.getByText(warning)).toBeInTheDocument();

		await user.type(
			dialog.getByLabelText("Value of Authorization"),
			"Bearer new",
		);
		expect(dialog.queryByText(warning)).not.toBeInTheDocument();
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(serverUrl("s2"), {
				url: "https://new.example/mcp",
				headers: { Authorization: "Bearer new" },
			}),
		);
	});

	it("explains the API's refusal and keeps the dialog open", async () => {
		http.patch.mockRejectedValue({
			isAxiosError: true,
			response: {
				status: 400,
				data: { error_code: "AGENT_MCP_SECRETS_REENTRY_REQUIRED" },
			},
		});
		const { user, dialog, save } = await openEditServer(STDIO);

		await user.type(dialog.getByLabelText("Command"), "-next");
		await user.click(save);

		expect(await dialog.findByRole("alert")).toHaveTextContent(
			"The server was not saved",
		);
	});

	it.each([
		{
			why: "permission is missing",
			status: 403,
			data: { error_code: "FORBIDDEN", error: "You need agents:write." },
			message: "You need agents:write.",
		},
		{
			why: "the server is gone",
			status: 404,
			data: { error_code: "AGENT_MCP_SERVER_NOT_FOUND", error: "not found" },
			message: "Failed to update the MCP server. Please try again.",
		},
	])("says that saving failed when $why", async ({ status, data, message }) => {
		http.patch.mockRejectedValue({
			isAxiosError: true,
			response: { status, data },
		});
		const { user, dialog, save } = await openEditServer(STDIO);
		if (status === 404) stored = [];

		await user.type(dialog.getByLabelText("Value of REGION"), "eu");
		await user.click(save);

		expect(await dialog.findByRole("alert")).toHaveTextContent(message);
	});

	it("saves a global agent's server through the global endpoint", async () => {
		const { user, dialog, save } = await openEditServer(STDIO, {
			global: true,
		});

		await user.type(dialog.getByLabelText("Value of REGION"), "eu");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(
				`/admin/agents/${A}/mcp-servers/s1`,
				{ env: { API_TOKEN: "***", REGION: "eu" } },
			),
		);
	});
});

describe("Adding an MCP server", () => {
	async function openAddServer() {
		const user = userEvent.setup();
		openTab("mcp-servers", [STDIO]);
		await user.click(screen.getByRole("button", { name: "Add server" }));
		const dialog = within(
			await screen.findByRole("dialog", { name: "Add MCP Server" }),
		);
		await user.type(dialog.getByPlaceholderText("filesystem"), "files");
		return { user, dialog };
	}

	it("forgets what was typed when it is closed without saving", async () => {
		const { user, dialog } = await openAddServer();
		await user.click(dialog.getByRole("button", { name: "Add variable" }));
		await user.type(dialog.getByLabelText("Name"), "TOKEN");
		await user.type(dialog.getByLabelText("Value of TOKEN"), "secret");
		await user.keyboard("{Escape}");
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);

		await user.click(screen.getByRole("button", { name: "Add server" }));
		const reopened = within(await screen.findByRole("dialog"));
		expect(reopened.getByPlaceholderText("filesystem")).toHaveValue("");
		expect(reopened.queryByLabelText("Value of TOKEN")).not.toBeInTheDocument();
	});

	it("sends the environment variables of a stdio server", async () => {
		const { user, dialog } = await openAddServer();

		await user.type(dialog.getByPlaceholderText("npx"), "npx");
		await user.click(dialog.getByRole("button", { name: "Add variable" }));
		await user.type(dialog.getByLabelText("Name"), "TOKEN");
		await user.type(dialog.getByLabelText("Value of TOKEN"), "secret");
		await user.click(dialog.getByRole("button", { name: "Add server" }));

		await waitFor(() => expect(http.post).toHaveBeenCalled());
		expect(http.post.mock.calls[0][1]).toMatchObject({
			command: "npx",
			env: { TOKEN: "secret" },
			headers: {},
		});
	});

	it("sends the headers of an HTTP server, and not the variables typed before", async () => {
		const { user, dialog } = await openAddServer();

		await user.click(dialog.getByRole("button", { name: "Add variable" }));
		await user.type(dialog.getByLabelText("Name"), "TOKEN");
		await user.type(dialog.getByLabelText("Value of TOKEN"), "secret");
		await user.click(dialog.getByRole("combobox"));
		await user.click(await screen.findByRole("option", { name: "HTTP" }));
		await user.click(dialog.getByRole("button", { name: "Add header" }));
		await user.type(dialog.getByLabelText("Name"), "Authorization");
		await user.type(
			dialog.getByLabelText("Value of Authorization"),
			"Bearer abc",
		);
		await user.click(dialog.getByRole("button", { name: "Add server" }));

		await waitFor(() => expect(http.post).toHaveBeenCalled());
		expect(http.post.mock.calls[0][1]).toMatchObject({
			env: {},
			headers: { Authorization: "Bearer abc" },
		});
	});
});

describe("Adding an environment variable", () => {
	it("forgets what was typed when it is closed without saving", async () => {
		const user = userEvent.setup();
		openTab("env-vars", []);
		const open = async () => {
			await user.click(screen.getByRole("button", { name: "Add variable" }));
			return within(await screen.findByRole("dialog"));
		};
		const dialog = await open();
		await user.type(dialog.getByPlaceholderText("GITHUB_TOKEN"), "API_KEY");
		await user.click(dialog.getByRole("button", { name: "Cancel" }));
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);

		expect((await open()).getByPlaceholderText("GITHUB_TOKEN")).toHaveValue("");
	});
});

describe("Editing an environment variable", () => {
	async function openEditEnvVar(opts?: { global?: boolean }) {
		const user = userEvent.setup();
		openTab("env-vars", [], opts);
		await user.click(screen.getByRole("button", { name: "Edit GITHUB_TOKEN" }));
		const dialog = within(
			await screen.findByRole("dialog", { name: "Edit Environment Variable" }),
		);
		const save = dialog.getByRole("button", { name: "Save changes" });
		return { user, dialog, save };
	}

	it("replaces the value and never shows the saved one", async () => {
		const { user, dialog, save } = await openEditEnvVar();

		const value = dialog.getByLabelText("New value");
		expect(value).toHaveValue("");
		expect(value).toHaveAttribute("type", "password");
		expect(dialog.getByText("GITHUB_TOKEN")).toBeInTheDocument();
		expect(save).toBeDisabled();

		await user.type(value, "ghp_new");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(
				`/projects/${P}/agents/${A}/env-vars/v1`,
				{ value: "ghp_new" },
			),
		);
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
	});

	it("uses the global endpoint for a global agent", async () => {
		const { user, dialog, save } = await openEditEnvVar({ global: true });

		await user.type(dialog.getByLabelText("New value"), "ghp_new");
		await user.click(save);

		await waitFor(() =>
			expect(http.patch).toHaveBeenCalledWith(
				`/admin/agents/${A}/env-vars/v1`,
				{ value: "ghp_new" },
			),
		);
	});

	it("explains why a variable that redirects the API key is refused", async () => {
		http.patch.mockRejectedValue({
			isAxiosError: true,
			response: {
				status: 400,
				data: { error_code: "AGENT_ENV_VAR_REDIRECTS_API_KEY" },
			},
		});
		const { user, dialog, save } = await openEditEnvVar();

		await user.type(dialog.getByLabelText("New value"), "x");
		await user.click(save);

		expect(await dialog.findByRole("alert")).toHaveTextContent(
			"This variable changes where the stored API key is sent.",
		);
	});
});
