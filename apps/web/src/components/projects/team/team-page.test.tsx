// The Team page of a project in a group, against a small stand-in for the API.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	Link: ({
		to,
		params,
		children,
		...rest
	}: {
		to: string;
		params?: { groupId: string };
		children?: ReactNode;
	}) => (
		<a href={to.replace("$groupId", params?.groupId ?? "")} {...rest}>
			{children}
		</a>
	),
}));
const http = vi.hoisted(() => ({
	get: vi.fn(),
	post: vi.fn(),
	put: vi.fn(),
	patch: vi.fn(),
	delete: vi.fn(),
}));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

import { makeRole } from "@/test/render-with-queries";
import { toggleRole } from "@/test/role-select";
import { TeamPage } from "./team-page";

const EDITOR = makeRole("r1", "Delivery editor");
const VIEWER = makeRole("r2", "Viewer");

const member = (
	id: string,
	name: string,
	roles: { id: string; name: string }[],
	group_roles: { id: string; name: string }[] = [],
) => ({
	id,
	project_id: "p1",
	user_id: id,
	username: id,
	full_name: name,
	member_type: "human",
	description: "",
	roles,
	group_roles,
});

let api: {
	groups: { id: string; name: string; actions: string[] }[];
	members: ReturnType<typeof member>[];
	actions: string[];
	requests: { user_id: string; username: string; message: string }[];
};

function answer(url: string): unknown {
	const page = (items: unknown[]) => ({
		items,
		next_cursor: null,
		total_count: items.length,
	});
	switch (url) {
		case "/projects/p1":
			return { id: "p1", name: "Customer portal", project_group_id: "g1" };
		case "/project-groups":
			return { items: api.groups };
		case "/projects/p1/members":
			return page(api.members);
		case "/projects/p1/access-requests":
			return {
				items: api.requests.map((r) => ({
					full_name: "",
					created_at: new Date().toISOString(),
					...r,
				})),
			};
		case "/projects/p1/roles":
			return page([EDITOR, VIEWER]);
		case "/users/me/global-permissions":
		case "/projects/p1/members/me/permissions":
			return { actions: api.actions };
	}
	throw new Error(`unexpected request: ${url}`);
}

beforeEach(() => {
	vi.clearAllMocks();
	api = {
		groups: [
			{ id: "g1", name: "Acme Logistics", actions: ["project_groups:read"] },
		],
		members: [
			member("dana", "Dana Fox", [EDITOR]),
			member("noor", "Noor Haddad", [], [VIEWER]),
			member("ada", "Ada Byrne", [EDITOR], [VIEWER]),
		],
		actions: [
			"project.members:read",
			"project.members:write",
			"roles:assign",
			"roles:read",
		],
		requests: [],
	};
	http.get.mockImplementation(async (url: string) => ({
		data: { data: answer(url) },
	}));
	http.put.mockResolvedValue({ data: { data: [] } });
	http.patch.mockResolvedValue({ data: { data: {} } });
	http.delete.mockResolvedValue({ data: {} });
});

function renderPage() {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<TeamPage projectId="p1" />
		</QueryClientProvider>,
	);
	return userEvent.setup();
}

/** The part of the list that shows one member. */
const row = async (handle: string) =>
	within(
		(await screen.findByText(`@${handle}`)).closest(
			".rounded-xl",
		) as HTMLElement,
	);

type Row = Awaited<ReturnType<typeof row>>;

/** The roles the row lists as held through the group. */
const throughGroup = async (member: Row) =>
	within(await member.findByRole("list", { name: "Through the group:" }))
		.getAllByRole("listitem")
		.map((item) => item.textContent);

async function openMenu(handle: string) {
	const user = renderPage();
	const actions = { name: "Member actions" };
	await user.click(await (await row(handle)).findByRole("button", actions));
	await screen.findByRole("menu");
	const items = screen.getAllByRole("menuitem");
	const item = (name: string) => screen.getByRole("menuitem", { name });
	return { user, item, texts: items.map((item) => item.textContent) };
}

describe("roles", () => {
	it("tells the roles through the group from the direct ones", async () => {
		renderPage();
		const ada = await row("ada");
		expect(
			await ada.findByRole("button", {
				name: /^Change role: Delivery editor$/,
			}),
		).toBeInTheDocument();
		expect(await throughGroup(ada)).toEqual(["Viewer"]);

		const noor = await row("noor");
		expect(
			noor.getByRole("button", { name: "Change role: No direct role" }),
		).toHaveTextContent("No direct role");
		expect(await throughGroup(noor)).toEqual(["Viewer"]);

		const dana = await row("dana");
		expect(dana.queryByRole("list")).not.toBeInTheDocument();
	});

	it("can take away every direct role of someone in the group", async () => {
		const user = renderPage();
		await user.click(
			await (await row("ada")).findByRole("button", { name: /^Change role/ }),
		);
		expect(
			await screen.findByText(
				"Choose the roles Ada Byrne has directly in this project. The roles through the group stay as they are.",
			),
		).toBeInTheDocument();
		await toggleRole(/Delivery editor/);
		await user.click(screen.getByRole("button", { name: "Assign role" }));
		expect(http.put).toHaveBeenCalledWith("/projects/p1/members/ada/roles", {
			role_ids: [],
		});
	});

	it("shows them without controls to someone who may only read", async () => {
		api.actions = ["project.members:read"];
		renderPage();
		const noor = await row("noor");
		expect(await throughGroup(noor)).toEqual(["Viewer"]);
		expect(noor.queryByRole("button")).not.toBeInTheDocument();
	});
});

describe("access requests", () => {
	const section = () =>
		screen.findByRole("region", { name: "Access requests" });

	beforeEach(() => {
		api.requests = [
			{ user_id: "ann", username: "ann", message: "I review the designs" },
			{ user_id: "bob", username: "bob", message: "" },
		];
		// Either decision settles the request.
		http.post.mockImplementation(async (_url, body: { user_id: string }) => {
			api.requests = api.requests.filter((r) => r.user_id !== body.user_id);
			return { data: { data: {} } };
		});
		http.delete.mockImplementation(async (url: string) => {
			api.requests = api.requests.filter((r) => !url.endsWith(r.user_id));
			return { data: {} };
		});
	});

	it("lets someone in with the chosen role", async () => {
		const user = renderPage();
		expect(await section()).toHaveTextContent("I review the designs");
		await user.click(
			await screen.findByRole("button", { name: "Approve ann" }),
		);
		const dialog = await screen.findByRole("dialog", {
			name: "Give ann access",
		});
		const approve = within(dialog).getByRole("button", { name: "Approve" });
		expect(approve).toBeDisabled();
		await waitFor(() => within(dialog).getByRole("combobox"));
		await toggleRole(/Viewer/);
		await user.click(approve);

		await waitFor(() =>
			expect(http.post).toHaveBeenCalledWith("/projects/p1/members", {
				user_id: "ann",
				role_ids: ["r2"],
			}),
		);
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		expect(await section()).not.toHaveTextContent("@ann");
	});

	it("keeps the dialog open and says why someone could not be let in", async () => {
		http.post.mockRejectedValue({
			response: {
				status: 409,
				data: { error_code: "PROJECT_MEMBER_ALREADY_ADDED" },
			},
		});
		const user = renderPage();
		await user.click(
			await screen.findByRole("button", { name: "Approve ann" }),
		);
		await waitFor(() => screen.getByRole("combobox", { name: /Role/ }));
		await toggleRole(/Viewer/, /Role/);
		await user.click(screen.getByRole("button", { name: "Approve" }));
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"already a member",
		);
	});

	it("declines a request and hides the section after the last one", async () => {
		const user = renderPage();
		for (const name of ["ann", "bob"]) {
			await user.click(
				await screen.findByRole("button", { name: `Decline ${name}` }),
			);
			expect(http.delete).toHaveBeenCalledWith(
				`/projects/p1/access-requests/${name}`,
			);
		}
		await waitFor(() =>
			expect(screen.queryByRole("region")).not.toBeInTheDocument(),
		);
	});

	it("offers only declining without the right to assign roles", async () => {
		api.actions = ["project.members:read", "project.members:write"];
		renderPage();
		await section();
		expect(
			screen.getByRole("button", { name: "Decline ann" }),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Approve ann" }),
		).not.toBeInTheDocument();
	});

	it("does not ask for them for someone who cannot decide", async () => {
		api.actions = ["project.members:read"];
		renderPage();
		await row("dana");
		expect(http.get).not.toHaveBeenCalledWith("/projects/p1/access-requests");
	});
});

describe("removing a member", () => {
	it("is offered for someone added to the project itself", async () => {
		const { texts } = await openMenu("dana");
		expect(texts).toEqual(["Edit description", "Remove member"]);
	});

	it("explains where to remove someone who is in the group", async () => {
		const { item, texts } = await openMenu("noor");
		expect(texts).toEqual([
			"Edit description",
			'Has access through the project group "Acme Logistics" and can only be removed there.',
			"Open group members",
		]);
		expect(item("Open group members")).toHaveAttribute(
			"href",
			"/project-groups/g1",
		);
	});

	it("has no link for someone who may not see the group's members", async () => {
		api.groups[0].actions = [];
		const { texts } = await openMenu("noor");
		expect(texts).toEqual([
			"Edit description",
			expect.stringContaining("Acme Logistics"),
		]);
	});

	it("does not name a group the viewer cannot see", async () => {
		api.groups = [];
		const { texts } = await openMenu("ada");
		expect(texts).toEqual([
			"Edit description",
			"Has access through the project's group and can only be removed by someone who manages that group.",
		]);
	});

	it("says so when they have joined the group meanwhile", async () => {
		http.delete.mockRejectedValue({
			response: {
				status: 409,
				data: { error_code: "PROJECT_MEMBER_FROM_GROUP" },
			},
		});
		const { user, item } = await openMenu("dana");
		await user.click(item("Remove member"));
		api.members = [member("dana", "Dana Fox", [EDITOR], [VIEWER])];
		await user.click(await screen.findByRole("button", { name: "Remove" }));
		expect(
			await screen.findByText(
				"This member now has access through the project's group and can only be removed there.",
			),
		).toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "Cancel" }));
		expect(await throughGroup(await row("dana"))).toEqual(["Viewer"]);
	});

	it("stays open while the request runs", async () => {
		http.delete.mockReturnValue(new Promise(() => {}));
		const { user, item } = await openMenu("dana");
		await user.click(item("Remove member"));
		await user.click(await screen.findByRole("button", { name: "Remove" }));
		await user.keyboard("{Escape}");
		expect(screen.getByRole("dialog")).toBeInTheDocument();
	});
});

describe("the description of a member", () => {
	const text = () => screen.getByRole("textbox", { name: "Description" });
	const save = () => screen.getByRole("button", { name: "Save" });

	async function openEditor(handle: string) {
		const { user, item } = await openMenu(handle);
		await user.click(item("Edit description"));
		await screen.findByRole("dialog", { name: "Edit description" });
		return user;
	}

	it.each([
		["an agent", { member_type: "agent" }],
		["a service account", { member_type: "service_account" }],
	])("cannot be edited for %s", async (_, type) => {
		api.members = [{ ...member("helper", "Helper", [EDITOR]), ...type }];
		const user = renderPage();
		await user.click(
			await screen.findByRole("button", { name: "Member actions" }),
		);
		expect(
			(await screen.findAllByRole("menuitem")).map((i) => i.textContent),
		).toEqual(["Remove member"]);
	});

	it("is not offered to someone who may only assign roles", async () => {
		api.actions = ["project.members:read", "roles:assign", "roles:read"];
		renderPage();
		const dana = await row("dana");
		await dana.findByRole("button", { name: /^Change role/ });
		expect(
			dana.queryByRole("button", { name: "Member actions" }),
		).not.toBeInTheDocument();
	});

	it("is saved, and the focus goes back to the menu button", async () => {
		const user = await openEditor("noor");
		expect(save()).toBeDisabled();
		await user.type(text(), " Mobile app ");
		await user.click(save());
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		expect(http.patch).toHaveBeenCalledWith("/projects/p1/members/noor", {
			description: "Mobile app",
		});
		await waitFor(async () =>
			expect(
				(await row("noor")).getByRole("button", { name: "Member actions" }),
			).toHaveFocus(),
		);
	});

	it("stays open while the request runs, and sends it once", async () => {
		http.patch.mockReturnValue(new Promise(() => {}));
		const user = await openEditor("dana");
		await user.type(text(), "Mobile app");
		await user.dblClick(save());
		await user.keyboard("{Escape}");
		expect(
			screen.getByRole("dialog", { name: "Edit description" }),
		).toBeInTheDocument();
		expect(http.patch).toHaveBeenCalledTimes(1);
	});

	it("keeps the text when saving fails, and forgets it on closing", async () => {
		api.members[0].description = "Backend";
		http.patch.mockRejectedValue(new Error("offline"));
		const user = await openEditor("dana");
		await user.type(text(), " and data");
		await user.click(save());
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Failed to save description.",
		);
		expect(text()).toHaveValue("Backend and data");

		await user.click(screen.getByRole("button", { name: "Cancel" }));
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		await user.click(
			(await row("dana")).getByRole("button", { name: "Member actions" }),
		);
		await user.click(
			await screen.findByRole("menuitem", { name: "Edit description" }),
		);
		await screen.findByRole("dialog");
		expect(text()).toHaveValue("Backend");
		expect(
			screen.queryByText("Failed to save description."),
		).not.toBeInTheDocument();
	});
});
