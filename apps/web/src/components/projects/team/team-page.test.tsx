// The Team page of a project in a group, against a small stand-in for the API.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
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
	put: vi.fn(),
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
	roles,
	group_roles,
});

let api: {
	groups: { id: string; name: string; actions: string[] }[];
	members: ReturnType<typeof member>[];
	actions: string[];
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
	};
	http.get.mockImplementation(async (url: string) => ({
		data: { data: answer(url) },
	}));
	http.put.mockResolvedValue({ data: { data: [] } });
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
	return { user, items, texts: items.map((item) => item.textContent) };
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

describe("removing a member", () => {
	it("is offered for someone added to the project itself", async () => {
		const { texts } = await openMenu("dana");
		expect(texts).toEqual(["Remove member"]);
	});

	it("explains where to remove someone who is in the group", async () => {
		const { items, texts } = await openMenu("noor");
		expect(texts).toEqual([
			'Has access through the project group "Acme Logistics" and can only be removed there.',
			"Open group members",
		]);
		expect(items[1]).toHaveAttribute("href", "/project-groups/g1");
	});

	it("has no link for someone who may not see the group's members", async () => {
		api.groups[0].actions = [];
		const { texts } = await openMenu("noor");
		expect(texts).toEqual([expect.stringContaining("Acme Logistics")]);
	});

	it("does not name a group the viewer cannot see", async () => {
		api.groups = [];
		const { texts } = await openMenu("ada");
		expect(texts).toEqual([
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
		const { user, items } = await openMenu("dana");
		await user.click(items[0]);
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
		const { user, items } = await openMenu("dana");
		await user.click(items[0]);
		await user.click(await screen.findByRole("button", { name: "Remove" }));
		await user.keyboard("{Escape}");
		expect(screen.getByRole("dialog")).toBeInTheDocument();
	});
});
