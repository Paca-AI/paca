// The page of a project group's members against a small stand-in for the API.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Link: ({ to, children, ...rest }: { to: string; children?: ReactNode }) => (
		<a href={to} {...rest}>
			{children}
		</a>
	),
}));
const http = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));
const showErrorToast = vi.hoisted(() => vi.fn());
vi.mock("@/lib/notify", () => ({ showErrorToast }));

import {
	type ProjectGroupMember,
	projectGroupsQueryOptions,
} from "@/lib/project-group-api";
import { makeRole } from "@/test/render-with-queries";
import { roleOption, toggleRole } from "@/test/role-select";
import { GroupMembersPage } from "./group-members-page";

const EDITOR = {
	...makeRole("r1", "Delivery editor"),
	// Only usable in a project or a group, never for the whole workspace.
	policy: {
		version: "1",
		statements: [
			{ effect: "Allow", actions: ["tasks:write"], resources: ["project/*"] },
		],
	},
} as ReturnType<typeof makeRole>;
const VIEWER = makeRole("r2", "Viewer", { "projects:read": true });
const summary = ({ id, name }: { id: string; name: string }) => ({ id, name });

const member = (
	id: string,
	name: string,
	over: Partial<ProjectGroupMember> = {},
): ProjectGroupMember => ({
	account_id: id,
	type: "human",
	name,
	username: id,
	roles: [summary(EDITOR)],
	limited_by_allowlist: false,
	deleted: false,
	...over,
});
const user = (id: string, name: string) => ({
	id,
	username: id,
	full_name: name,
});
const agent = (id: string, name: string) => ({ id, name, handle: id });

const MANAGE = ["project_groups:read", "project_groups:write", "roles:assign"];
const ADMIN = ["roles:read", "users:read", "projects:read"];

/** What the stand-in answers; an Error fails the request. */
let api: {
	groupActions: string[];
	projectCount: number;
	members: ProjectGroupMember[] | Error;
	pageSize: number;
	actions: string[];
	roles: ReturnType<typeof makeRole>[];
};

const refusal = (status: number, code: string) =>
	Object.assign(new Error(code), {
		isAxiosError: true,
		response: { status, data: { error_code: code } },
	});

function answer(url: string, params: Record<string, string> = {}): unknown {
	const page = (items: unknown[]) => ({
		items,
		next_cursor: null,
		total_count: items.length,
	});
	switch (url) {
		case "/project-groups":
			return {
				items: [
					{
						id: "g1",
						name: "Acme Logistics",
						project_count: api.projectCount,
						actions: api.groupActions,
					},
				],
			};
		case "/project-groups/g1/members": {
			if (api.members instanceof Error) return api.members;
			const found = api.members.filter((m) =>
				m.name.toLowerCase().includes((params.search ?? "").toLowerCase()),
			);
			const start = Number(params.cursor ?? 0);
			const end = start + api.pageSize;
			return {
				items: found.slice(start, end),
				next_cursor: end < found.length ? String(end) : null,
			};
		}
		case "/users/me/global-permissions":
			return { actions: api.actions };
		case "/admin/roles":
			return page(
				api.roles.filter(
					(r) =>
						(!params.ids || params.ids.split(",").includes(r.id)) &&
						r.name.toLowerCase().includes((params.search ?? "").toLowerCase()),
				),
			);
		case "/admin/users/cursor":
			return page([user("u1", "Dana Fox"), user("u2", "Noor Haddad")]);
		case "/agents":
			return page([agent("a1", "Triage Bot"), agent("a2", "Release Bot")]);
	}
	throw new Error(`unexpected request: ${url}`);
}

beforeEach(() => {
	vi.clearAllMocks();
	api = {
		groupActions: MANAGE,
		projectCount: 3,
		members: [member("u1", "Dana Fox")],
		pageSize: 30,
		actions: ADMIN,
		roles: [EDITOR, VIEWER],
	};
	http.get.mockImplementation(
		async (url: string, config?: { params?: Record<string, string> }) => {
			const data = answer(url, config?.params);
			if (data instanceof Error) throw data;
			return { data: { data } };
		},
	);
	http.put.mockResolvedValue({ data: {} });
});

let queryClient: QueryClient;

function renderPage(groupId = "g1") {
	queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	render(
		<QueryClientProvider client={queryClient}>
			<GroupMembersPage groupId={groupId} />
		</QueryClientProvider>,
	);
	return userEvent.setup();
}

/** Leaves the requests for `url` unanswered until the returned function is
 *  called. */
function holdGet(url: string) {
	const answerNow = http.get.getMockImplementation() as typeof http.get;
	const waiting: (() => void)[] = [];
	http.get.mockImplementation((requested: string, config: unknown) =>
		requested === url
			? new Promise((resolve) => {
					waiting.push(() => resolve(answerNow(requested, config)));
				})
			: answerNow(requested, config),
	);
	return () => {
		http.get.mockImplementation(answerNow);
		for (const release of waiting) release();
	};
}

/** Puts off the answer to the next PUT until the returned function is called. */
function holdPut() {
	let settle = (_error?: Error) => {};
	http.put.mockReturnValueOnce(
		new Promise((resolve, reject) => {
			settle = (error) => (error ? reject(error) : resolve({ data: {} }));
		}),
	);
	return (error?: Error) => settle(error);
}

const button = (name: string | RegExp) => screen.findByRole("button", { name });
const rows = () =>
	within(screen.getByRole("list", { name: "Members" })).getAllByRole(
		"listitem",
	);

describe("the list", () => {
	it("shows who is in the group, what they are and their roles", async () => {
		api.pageSize = 2;
		api.members = [
			member("u1", "Dana Fox", { roles: [EDITOR, VIEWER].map(summary) }),
			member("a1", "Triage Bot", { type: "agent" }),
			member("s1", "Billing sync", { type: "service_account" }),
		];
		const user = renderPage();
		await user.click(await button("Load more"));
		await waitFor(() => expect(rows()).toHaveLength(3));
		expect(rows()[0]).toHaveTextContent(/Dana Fox.*Delivery editor.*Viewer/);
		expect(rows()[1]).toHaveTextContent(/Triage Bot.*Agent/);
		expect(rows()[2]).toHaveTextContent(/Billing sync.*Service account/);
	});

	it("tells two people with the same name apart", async () => {
		api.members = [
			member("u1", "Alex Kim", { username: "alex.kim" }),
			member("u2", "Alex Kim", { username: "alex.berlin" }),
			member("s1", "Billing sync", { type: "service_account", username: "" }),
		];
		const user = renderPage();
		await screen.findByText("Billing sync");
		expect(rows()[0]).toHaveTextContent("@alex.kim");
		expect(rows()[1]).toHaveTextContent("@alex.berlin");
		expect(rows()[2]).not.toHaveTextContent("@");

		await user.click(
			within(rows()[1]).getByRole("button", { name: /^Member actions/ }),
		);
		await user.click(
			await screen.findByRole("menuitem", { name: "Remove member" }),
		);
		expect(
			await screen.findByText(/^Alex Kim \(@alex\.berlin\) loses/),
		).toBeInTheDocument();
	});

	it("marks an agent that is not allowed in every project, and says why", async () => {
		api.members = [
			member("a1", "Triage Bot", { type: "agent", limited_by_allowlist: true }),
			member("a2", "Release Bot", { type: "agent" }),
		];
		renderPage();
		await screen.findByText("Triage Bot");
		expect(rows()[0]).toHaveTextContent(
			/Limited.*only allowed in some projects of the group.*no access to the others/,
		);
		expect(rows()[1]).not.toHaveTextContent("Limited");
	});

	it("marks a deleted user, who can only be taken out", async () => {
		api.members = [
			member("u1", "Dana Fox", { deleted: true }),
			member("u2", "Noor Haddad"),
		];
		const user = renderPage();
		await screen.findByText("Dana Fox");
		expect(rows()[0]).toHaveTextContent(/Dana Fox.*Deleted.*Delivery editor/);
		expect(rows()[1]).not.toHaveTextContent("Deleted");
		const inRow = within(rows()[0]);
		expect(
			inRow.queryByRole("button", { name: /^Change role/ }),
		).not.toBeInTheDocument();
		await user.click(inRow.getByRole("button", { name: /^Member actions/ }));
		await user.click(
			await screen.findByRole("menuitem", { name: "Remove member" }),
		);
		const dialog = await screen.findByRole("alertdialog");
		expect(dialog).toHaveAccessibleDescription(
			"The account of Dana Fox (@u1) is deleted and has no access. This takes it out of the group.",
		);
		await user.click(
			within(dialog).getByRole("button", { name: "Remove member" }),
		);
		expect(http.put.mock.calls).toEqual([
			["/project-groups/g1/members/u1", { role_ids: [] }],
		]);
	});

	it("finds a member by name", async () => {
		api.members = [member("u1", "Dana Fox"), member("u2", "Noor Haddad")];
		const user = renderPage();
		const search = await screen.findByRole("searchbox", {
			name: "Search members",
		});
		await user.type(search, "noor");
		await waitFor(() => expect(rows()).toHaveLength(1));
		expect(rows()[0]).toHaveTextContent("Noor Haddad");
		await user.clear(search);
		await user.type(search, "zzz");
		expect(await screen.findByText("No members match")).toBeInTheDocument();
	});

	it.each([
		["may only read", ["project_groups:read"]],
		[
			"may not assign any role in the group",
			["project_groups:read", "project_groups:write"],
		],
	])("has no controls for someone who %s", async (_name, actions) => {
		api.groupActions = actions;
		renderPage();
		await screen.findByText("Dana Fox");
		expect(screen.getByText("Delivery editor")).toBeInTheDocument();
		for (const name of ["Add member", /^Change role/, /^Member actions/]) {
			expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
		}
	});

	it.each([
		["Add member", MANAGE, 1],
		["nothing to press", ["project_groups:read", "project_groups:write"], 0],
	])("is empty with %s", async (_name, actions, buttons) => {
		api.groupActions = actions;
		api.members = [];
		renderPage();
		expect(await screen.findByText("No members yet")).toBeInTheDocument();
		expect(
			within(
				screen.getByText("No members yet").parentElement as HTMLElement,
			).queryAllByRole("button"),
		).toHaveLength(buttons);
	});

	it.each([
		["holds no right to see them", [], [member("u1", "Dana Fox")]],
		["is refused", ["project_groups:read"], refusal(403, "FORBIDDEN")],
	])("is closed to someone who %s", async (_name, actions, members) => {
		api.groupActions = actions;
		api.members = members;
		renderPage();
		expect(
			await screen.findByText(
				"You don't have permission to see the members of this group",
			),
		).toBeInTheDocument();
		expect(screen.queryByText("Dana Fox")).not.toBeInTheDocument();
	});

	it("does not say whether an unknown group exists", async () => {
		renderPage("g9");
		expect(
			await screen.findByText(/does not exist, or you cannot see it/),
		).toBeInTheDocument();
	});

	it("does not call a group unknown before the list of groups is up to date", async () => {
		renderPage("g1");
		await screen.findByText("Dana Fox");
		const release = holdGet("/project-groups");
		// As after coming from a page that knew the groups before this one was made.
		queryClient.setQueryData(projectGroupsQueryOptions.queryKey, []);
		void queryClient.invalidateQueries({
			queryKey: projectGroupsQueryOptions.queryKey,
			exact: true,
		});
		await waitFor(() =>
			expect(screen.queryByText("Dana Fox")).not.toBeInTheDocument(),
		);
		expect(screen.queryByText(/does not exist/)).not.toBeInTheDocument();
		release();
		expect(await screen.findByText("Dana Fox")).toBeInTheDocument();
	});

	it("keeps the search box when a search fails", async () => {
		const user = renderPage();
		const search = await screen.findByRole("searchbox", {
			name: "Search members",
		});
		api.members = refusal(500, "INTERNAL_ERROR");
		await user.type(search, "noor");
		expect(
			await screen.findByText("Could not load the group members."),
		).toBeInTheDocument();
		expect(search).toBeInTheDocument();
		expect(search).toHaveValue("noor");
		api.members = [member("u2", "Noor Haddad")];
		await user.click(await button("Retry"));
		await waitFor(() => expect(rows()[0]).toHaveTextContent("Noor Haddad"));
	});

	it("offers a retry when it cannot be loaded", async () => {
		api.members = refusal(500, "INTERNAL_ERROR");
		const user = renderPage();
		await screen.findByText("Could not load the group members.");
		api.members = [member("u1", "Dana Fox")];
		await user.click(await button("Retry"));
		expect(await screen.findByText("Dana Fox")).toBeInTheDocument();
	});
});

describe("adding a member", () => {
	async function openDialog() {
		const user = renderPage();
		await user.click(await button("Add member"));
		const dialog = within(await screen.findByRole("dialog"));
		return {
			user,
			dialog,
			submit: dialog.getByRole("button", { name: "Add member" }),
		};
	}

	it.each([
		[
			"how many projects they get",
			ADMIN,
			3,
			/gets access to every project in this group, also to those added later\. The group has 3 projects\./,
		],
		[
			"that nothing changes yet in an empty group",
			ADMIN,
			0,
			/gets access to every project in this group, also to those added later\. The group has no projects yet\./,
		],
		[
			"that there may be more projects than the viewer can see",
			["roles:read"],
			3,
			/gets access to every project in this group, also to those added later\. The group may also have projects you cannot see\./,
		],
	])("says %s", async (_name, actions, count, text) => {
		api.actions = actions;
		api.projectCount = count;
		const { dialog } = await openDialog();
		expect(await dialog.findByText(text)).toHaveTextContent(
			"Roles given directly in a project stay as they are.",
		);
	});

	it("offers only who is not in the group, on any page of it", async () => {
		api.pageSize = 1;
		api.members = [member("u9", "Ada Byrne"), member("u1", "Dana Fox")];
		const { dialog } = await openDialog();
		expect(
			await dialog.findByRole("button", { name: /Noor Haddad/ }),
		).toBeInTheDocument();
		expect(
			dialog.queryByRole("button", { name: /Dana Fox/ }),
		).not.toBeInTheDocument();
	});

	it("does not replace the roles of someone who was added meanwhile", async () => {
		const { user, dialog, submit } = await openDialog();
		await user.click(await dialog.findByRole("button", { name: /Noor/ }));
		await toggleRole(/Viewer/);
		expect(submit).toBeEnabled();
		api.members = [member("u1", "Dana Fox"), member("u2", "Noor Haddad")];
		await queryClient.invalidateQueries();
		await waitFor(() => expect(submit).toBeDisabled());
	});

	it("offers nobody while it is unknown who is in the group", async () => {
		http.get.mockImplementation(
			async (url: string, config?: { params?: Record<string, string> }) => {
				if (config?.params?.page_size && url.endsWith("/g1/members")) {
					throw refusal(500, "INTERNAL_ERROR");
				}
				return { data: { data: answer(url, config?.params) } };
			},
		);
		const { dialog } = await openDialog();
		expect(
			await dialog.findByText(/Could not load the group members/),
		).toBeInTheDocument();
		expect(dialog.queryByText(/Noor Haddad/)).not.toBeInTheDocument();
		expect(http.get).not.toHaveBeenCalledWith(
			"/admin/users/cursor",
			expect.anything(),
		);
	});

	it("adds the person with the picked roles, and lists them", async () => {
		const { user, dialog, submit } = await openDialog();
		await user.click(await dialog.findByRole("button", { name: /Noor/ }));
		expect(submit).toBeDisabled();
		await toggleRole(/Delivery editor/);
		api.members = [member("u1", "Dana Fox"), member("u2", "Noor Haddad")];
		await user.click(submit);
		expect(http.put.mock.calls).toEqual([
			["/project-groups/g1/members/u2", { role_ids: ["r1"] }],
		]);
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		expect(rows()).toHaveLength(2);
	});

	it("says that an agent only gets the projects it is allowed in", async () => {
		const { user, dialog } = await openDialog();
		const hint = /only gets access to the projects it is allowed in/;
		expect(dialog.queryByText(hint)).not.toBeInTheDocument();
		await user.click(dialog.getByRole("tab", { name: "AI Agent" }));
		expect(dialog.getByText(hint)).toBeInTheDocument();
		expect(await dialog.findByText("Triage Bot")).toBeInTheDocument();
	});

	it("keeps showing a picked role after a search for another one", async () => {
		const { user, dialog } = await openDialog();
		await toggleRole(/Viewer/);
		await user.type(
			await screen.findByRole("combobox", { name: "Search roles" }),
			"delivery",
		);
		await waitFor(() =>
			expect(
				screen.queryByRole("option", { name: "Viewer" }),
			).not.toBeInTheDocument(),
		);
		await toggleRole(/Delivery editor/);
		expect(
			dialog.getByRole("combobox", { name: /role/i, hidden: true }),
		).toHaveTextContent(/Viewer.*Delivery editor/);
	});

	it("submits once, and stays open until it is done", async () => {
		const settle = holdPut();
		const { user, dialog, submit } = await openDialog();
		await user.click(await dialog.findByRole("button", { name: /Noor/ }));
		await toggleRole(/Viewer/);
		await user.click(submit);
		await user.click(submit);
		await user.keyboard("{Escape}");
		expect(http.put).toHaveBeenCalledTimes(1);
		expect(submit).toBeInTheDocument();
		expect(dialog.getByRole("button", { name: "Cancel" })).toBeDisabled();
		settle();
		await waitFor(() => expect(submit).not.toBeInTheDocument());
	});

	it("keeps the picks when it is refused, and says why", async () => {
		http.put.mockRejectedValue(refusal(403, "FORBIDDEN"));
		const { user, dialog, submit } = await openDialog();
		await user.click(await dialog.findByRole("button", { name: /Noor/ }));
		await toggleRole(/Viewer/);
		await user.click(submit);
		expect(
			await dialog.findByText(/don't have permission to assign/),
		).toBeInTheDocument();
		expect(dialog.getByText("Noor Haddad")).toBeInTheDocument();
	});

	it("tells someone who may not see the roles whom to ask", async () => {
		api.actions = ["users:read"];
		const { dialog } = await openDialog();
		expect(
			await dialog.findByText(/have permission to see the workspace roles/),
		).toBeInTheDocument();
	});

	it("says that the right to see the users is missing, not that there are none", async () => {
		api.actions = ["roles:read"];
		const { user, dialog } = await openDialog();
		expect(
			await dialog.findByText(/have permission to see the users/),
		).toBeInTheDocument();
		expect(dialog.queryByText(/No users available/)).not.toBeInTheDocument();
		await user.click(dialog.getByRole("tab", { name: "AI Agent" }));
		expect(
			await dialog.findByRole("button", { name: /Triage Bot/ }),
		).toBeInTheDocument();
	});
});

describe("while the rights of the viewer are loading", () => {
	const missing = /have permission to see the workspace roles/;

	it.each<[string | RegExp]>([
		["Add member"],
		[/^Change role/],
	])("%s does not say that one is missing", async (name) => {
		const release = holdGet("/users/me/global-permissions");
		const user = renderPage();
		await user.click(await button(name));
		await screen.findByRole("dialog");
		expect(screen.queryByText(missing)).not.toBeInTheDocument();
		release();
		expect(await screen.findByRole("combobox")).toBeInTheDocument();
	});
});

describe("changing the roles of a member", () => {
	async function openDialog() {
		const user = renderPage();
		await user.click(await button(/^Change role/));
		await roleOption(/Viewer/);
		return user;
	}

	it("replaces them after saying what the change reaches", async () => {
		const user = await openDialog();
		await toggleRole(/Viewer/);
		expect(
			screen.getByText(
				/The change applies to every project in this group, .* The group has 3 projects\./,
			),
		).toHaveTextContent("Roles given directly in a project stay as they are.");
		api.members = [member("u1", "Dana Fox", { roles: [summary(VIEWER)] })];
		await toggleRole(/Delivery editor/);
		await user.click(await button("Assign role"));
		expect(http.put.mock.calls).toEqual([
			["/project-groups/g1/members/u1", { role_ids: ["r2"] }],
		]);
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		expect(rows()[0]).not.toHaveTextContent("Delivery editor");
	});

	it("keeps showing what is added after a search for another role", async () => {
		const user = await openDialog();
		await toggleRole(/Viewer/);
		await user.type(
			screen.getByRole("combobox", { name: "Search roles" }),
			"delivery",
		);
		await waitFor(() =>
			expect(
				screen.queryByRole("option", { name: "Viewer" }),
			).not.toBeInTheDocument(),
		);
		expect(screen.getByText(/Adding/).parentElement).toHaveTextContent(
			"Viewer",
		);
		// Also after a pick from the new list.
		await toggleRole(/Delivery editor/);
		expect(screen.getByText(/Adding/).parentElement).toHaveTextContent(
			"Viewer",
		);
	});

	it("keeps the last role: leaving the group is its own action", async () => {
		await openDialog();
		expect(await roleOption(/Delivery editor/)).toHaveAttribute(
			"aria-disabled",
			"true",
		);
	});

	it("stays open while saving", async () => {
		const settle = holdPut();
		const user = await openDialog();
		await toggleRole(/Viewer/);
		await user.click(await button("Assign role"));
		await user.keyboard("{Escape}");
		expect(screen.getByRole("dialog")).toBeInTheDocument();
		settle(refusal(400, "ROLE_NOT_ATTACHABLE"));
		expect(
			await screen.findByText("That role no longer exists."),
		).toBeInTheDocument();
	});
});

describe("removing a member", () => {
	async function openDialog() {
		const user = renderPage();
		await user.click(await button("Member actions: Dana Fox"));
		await user.click(
			await screen.findByRole("menuitem", { name: "Remove member" }),
		);
		const dialog = await screen.findByRole("alertdialog");
		return {
			user,
			dialog,
			submit: within(dialog).getByRole("button", { name: "Remove member" }),
		};
	}

	it.each([
		[
			ADMIN,
			3,
			"loses the access they have through this group to all of its projects, and gets none to projects added later. The group has 3 projects.",
		],
		[ADMIN, 1, "The group has 1 project."],
		[ADMIN, 0, "The group has no projects yet."],
		[["roles:read"], 3, "The group may also have projects you cannot see."],
	])("says what is lost (%j, %i projects)", async (actions, count, text) => {
		api.actions = actions;
		api.projectCount = count;
		const { dialog } = await openDialog();
		expect(dialog).toHaveTextContent("Dana Fox");
		expect(dialog).toHaveTextContent(text);
		expect(dialog).toHaveTextContent(
			"Roles given directly in a project stay as they are.",
		);
		expect(http.put).not.toHaveBeenCalled();
	});

	it("takes them out of the group", async () => {
		const { user, submit } = await openDialog();
		api.members = [];
		await user.click(submit);
		expect(http.put.mock.calls).toEqual([
			["/project-groups/g1/members/u1", { role_ids: [] }],
		]);
		expect(await screen.findByText("No members yet")).toBeInTheDocument();
		expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
		await waitFor(() =>
			expect(
				screen.getByRole("heading", { name: "Acme Logistics" }),
			).toHaveFocus(),
		);
	});

	it("says that an agent only had the projects it is allowed in", async () => {
		api.members = [member("a1", "Dana Fox", { type: "agent" })];
		const { dialog } = await openDialog();
		expect(dialog).toHaveTextContent(
			/only gets access to the projects it is allowed in/,
		);
	});

	it("says why it was refused", async () => {
		http.put.mockRejectedValue(refusal(403, "FORBIDDEN"));
		const { user, dialog, submit } = await openDialog();
		await user.click(submit);
		await waitFor(() =>
			expect(showErrorToast).toHaveBeenCalledWith(
				expect.objectContaining({
					description:
						"You don't have permission to assign or remove one of these roles.",
				}),
			),
		);
		expect(dialog).toBeInTheDocument();
	});

	it("does it once, and stays open while it does", async () => {
		holdPut();
		const { user, dialog, submit } = await openDialog();
		await user.click(submit);
		await user.click(submit);
		await user.keyboard("{Escape}");
		expect(http.put).toHaveBeenCalledTimes(1);
		expect(dialog).toBeInTheDocument();
	});
});
