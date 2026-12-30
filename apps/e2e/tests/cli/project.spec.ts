// spec: features/cli/project.feature
//
// Projects and what a project is made of: groups, statuses, types, custom
// fields, sprints, views, members, roles and the search across them. Every
// change is read back, since the API ignores a field it does not know.

import fs from "node:fs";
import path from "node:path";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import {
	API_URL,
	allowPolicy,
	authRequest,
	BASE_URL,
	cleanupUsersByPrefix,
	createUserWithPassword,
	newRunId,
} from "../helpers/e2e-api";
import { asUser } from "../helpers/iam";
import { PacaCli } from "../helpers/paca-cli";

const USERS = "E2E_CLIPROJ_";
/** The smallest PNG there is: one grey pixel. */
export const PIXEL = Buffer.from(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNoAAAAggCBd81ytgAAAABJRU5ErkJggg==",
	"base64",
);

const names = async (cli: PacaCli, ...args: string[]) =>
	(await cli.table(...args)).map((row) => row.NAME);

test.describe("A project from the terminal", () => {
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "P");
		await authRequest(request);
		await cleanupUsersByPrefix(request, USERS);
	});

	test("is created, changed, grouped, starred and deleted", async ({
		cli,
		request,
		playwright,
	}) => {
		const project = await newProject(cli, "P");
		expect(await cli.table("project", "list", "--all")).toContainEqual({
			PREFIX: project.prefix,
			NAME: project.name,
			ID: project.id,
		});
		await cli.ok(
			"project",
			"edit",
			project.prefix,
			"--description",
			"Made in a terminal",
		);
		expect(await cli.json("project", "view", project.prefix)).toMatchObject({
			description: "Made in a terminal",
		});

		const picture = path.join(cli.home, "pixel.png");
		fs.writeFileSync(picture, PIXEL);
		await cli.ok("project", "avatar", "set", picture);
		const view = () =>
			cli.json<{ avatar_url?: string | null }>(
				"project",
				"view",
				project.prefix,
			);
		expect((await view()).avatar_url).toBeTruthy();
		await cli.ok("project", "avatar", "remove", "--yes");
		expect((await view()).avatar_url).toBeFalsy();

		await cli.ok("project", "star", project.prefix, "--starred", "true");
		const shortlist = () =>
			cli.json<{ starred: { id: string }[] }>("project", "shortlist");
		expect((await shortlist()).starred.map((p) => p.id)).toContain(project.id);
		await cli.ok("project", "star", project.prefix, "--starred", "false");
		expect((await shortlist()).starred.map((p) => p.id)).not.toContain(
			project.id,
		);

		expect(await cli.json("project", "stats")).toHaveProperty(
			"open_task_count",
		);
		await cli.ok("project", "trend", "--days", "7");
		expect(
			await cli.table("project", "activity", project.prefix),
		).toContainEqual(expect.objectContaining({ WHO: "Admin" }));
		expect(await cli.json("search", "--q", project.name)).toMatchObject({
			projects: [expect.objectContaining({ id: project.id })],
		});

		// The test stack reaches no Jev model, so testing one fails.
		await cli.ok(
			"project",
			"jev",
			"set",
			project.prefix,
			"--model",
			"jev-e2e",
			"--api-key",
			"not-a-key",
			"--base-url",
			"https://jev.invalid/v1",
		);
		expect(await cli.json("project", "view", project.prefix)).toMatchObject({
			jev_model: "jev-e2e",
			jev_configured: true,
		});
		await cli.refused(
			/Could not reach Jev/,
			"project",
			"jev",
			"test",
			project.prefix,
		);

		const group = `E2E group ${newRunId()}`;
		await cli.ok("project", "group", "create", "--name", group);
		await cli.ok("project", "group", "rename", group, "--name", `${group} 2`);
		expect(await names(cli, "project", "group", "list")).toContain(
			`${group} 2`,
		);
		await cli.ok("project", "move", project.prefix, "--group", `${group} 2`);
		const username = `${USERS}${newRunId()}`;
		await authRequest(request);
		await createUserWithPassword(request, playwright, {
			username,
			fullName: "Gail Grouped",
		});
		// A group's members take the workspace's roles.
		await cli.ok(
			"project",
			"group",
			"member",
			"set",
			`${group} 2`,
			username,
			"--role",
			"USER",
		);
		const members = () =>
			cli.table("project", "group", "member", "list", `${group} 2`);
		expect(await members()).toContainEqual(
			expect.objectContaining({ USERNAME: username, NAME: "Gail Grouped" }),
		);
		await cli.ok(
			"project",
			"group",
			"member",
			"set",
			`${group} 2`,
			username,
			"--role",
			"none",
		);
		expect(
			await cli.items("project", "group", "member", "list", `${group} 2`),
		).toEqual([]);
		await cli.ok("project", "move", project.prefix, "--group", "none");
		await cli.ok("project", "group", "delete", `${group} 2`, "--yes");
		expect((await cli.ok("project", "group", "list")).stdout).not.toContain(
			group,
		);

		await cli.ok("project", "delete", project.prefix, "--yes");
		expect((await cli.ok("project", "list", "--all")).stdout).not.toContain(
			project.name,
		);
	});

	test("has statuses, types, custom fields and sprints of its own", async ({
		cli,
	}) => {
		await newProject(cli, "P");

		await cli.ok("status", "create", "--name", "Review", "--category", "todo");
		await cli.ok("status", "edit", "Review", "--name", "In review");
		const statuses = () => names(cli, "status", "list");
		const all = await statuses();
		expect(all).toContain("In review");
		const reversed = [...all].reverse();
		await cli.ok("status", "reorder", "--status", reversed.join(","));
		expect(await statuses()).toEqual(reversed);
		await cli.ok("status", "set-default", "In review");
		expect(
			await cli.items<{ name: string; is_default: boolean }>("status", "list"),
		).toContainEqual(
			expect.objectContaining({ name: "In review", is_default: true }),
		);
		await cli.ok("status", "set-default", "Backlog");
		await cli.ok("status", "delete", "In review", "--yes");
		expect(await statuses()).not.toContain("In review");

		await cli.ok("type", "create", "--name", "Chore", "--color", "#336699");
		await cli.ok("type", "edit", "Chore", "--description", "Upkeep");
		expect(
			await cli.items<{ name: string; description: string }>("type", "list"),
		).toContainEqual(
			expect.objectContaining({ name: "Chore", description: "Upkeep" }),
		);
		await cli.ok("type", "set-default", "Chore");
		expect(await cli.table("type", "list")).toContainEqual(
			expect.objectContaining({ NAME: "Chore", DEFAULT: "true" }),
		);
		await cli.ok("type", "set-default", "Task");
		await cli.ok("type", "delete", "Chore", "--yes");
		expect(await names(cli, "type", "list")).not.toContain("Chore");

		const field = await cli.json<{ id: string }>(
			"field",
			"create",
			"--key",
			"severity",
			"--name",
			"Severity",
			"--type",
			"text",
			"--required",
			"false",
		);
		await cli.ok("field", "edit", field.id, "--name", "How bad");
		expect(await cli.json("field", "view", field.id)).toMatchObject({
			field_key: "severity",
			display_name: "How bad",
		});
		expect(await cli.table("field", "list")).toContainEqual({
			KEY: "severity",
			NAME: "How bad",
			TYPE: "text",
			ID: field.id,
		});
		await cli.ok("field", "delete", field.id, "--yes");
		expect(await cli.items("field", "list")).toEqual([]);

		await cli.ok(
			"sprint",
			"create",
			"--name",
			"One",
			"--goal",
			"Ship",
			"--start-date",
			"2030-01-07",
			"--end-date",
			"2030-01-20",
		);
		await cli.ok("sprint", "create", "--name", "Two");
		await cli.ok("sprint", "edit", "One", "--status", "active");
		expect(await cli.json("sprint", "view", "One")).toMatchObject({
			goal: "Ship",
			status: "active",
		});
		expect(await cli.table("sprint", "list")).toContainEqual(
			expect.objectContaining({ NAME: "One", STATUS: "active" }),
		);
		await cli.ok("task", "create", "--title", "Unfinished", "--sprint", "One");
		await cli.ok("sprint", "complete", "One", "--move-to", "Two");
		expect(await cli.json("sprint", "view", "One")).toMatchObject({
			status: "completed",
		});
		expect(await cli.items("task", "list", "--sprint", "Two")).toHaveLength(1);
		await cli.ok("sprint", "delete", "Two", "--yes");
		expect(await names(cli, "sprint", "list")).toEqual(["One"]);
	});

	test("has views that are ordered, and remember what each person set", async ({
		cli,
	}) => {
		await newProject(cli, "P");
		const task = await cli.json<{ id: string }>(
			"task",
			"create",
			"--title",
			"Card",
		);
		const view = await cli.json<{ id: string }>(
			"view",
			"create",
			"--name",
			"Mine",
			"--type",
			"board",
		);
		await cli.ok("view", "edit", view.id, "--name", "Ours");
		expect(await cli.json("view", "view", view.id)).toMatchObject({
			name: "Ours",
			view_type: "board",
		});

		await cli.ok(
			"view",
			"config",
			"set",
			view.id,
			"--config",
			'{"column_by":"status"}',
		);
		await cli.ok("view", "config", "reset", view.id, "--yes");

		const positions = async () =>
			JSON.stringify(await cli.json("view", "positions", view.id));
		await cli.ok("view", "move", view.id, task.id, "--position", "5");
		expect(await positions()).toContain('"position":5');
		await cli.ok(
			"view",
			"bulk-move",
			view.id,
			"--items",
			JSON.stringify([{ task_id: task.id, position: 9 }]),
		);
		expect(await positions()).toContain('"position":9');

		const ids = async () =>
			(await cli.items("view", "list")).map((item) => item.id);
		const reversed = [...(await ids())].reverse();
		await cli.ok("view", "reorder", "--view", reversed.join(","));
		expect(await ids()).toEqual(reversed);
		await cli.ok("view", "delete", view.id, "--yes");
		expect(await ids()).not.toContain(view.id);
	});

	test("has members, with roles that say what they may do", async ({
		cli,
		request,
		playwright,
	}) => {
		const project = await newProject(cli, "P");
		const username = `${USERS}${newRunId()}`;
		await authRequest(request);
		await createUserWithPassword(request, playwright, {
			username,
			fullName: "Morgan Member",
		});

		const policy = JSON.stringify(
			allowPolicy(["projects:read"], { projectId: project.id }),
		);
		await cli.ok("role", "create", "--name", "Readers", "--policy", policy);
		await cli.ok("role", "edit", "Readers", "--description", "Only read");
		expect(await cli.json("role", "view", "Readers")).toMatchObject({
			description: "Only read",
		});
		expect(await names(cli, "role", "list")).toContain("Readers");
		expect((await cli.ok("role", "actions")).stdout).toContain("projects:read");
		expect(await cli.table("role", "attributes")).toContainEqual(
			expect.objectContaining({ KEY: "principal.id" }),
		);
		expect(
			await cli.json("role", "validate", "--policy", policy),
		).toMatchObject({ valid: true });
		await cli.ok(
			"role",
			"simulate",
			"--policy",
			policy,
			"--action",
			"projects:read",
			"--resource",
			`project/${project.id}`,
		);

		await cli.ok("member", "add", "--user", username, "--role", "Viewer");
		expect(await cli.table("member", "list")).toContainEqual(
			expect.objectContaining({ USERNAME: username, NAME: "Morgan Member" }),
		);
		await cli.ok("member", "edit", username, "--description", "Reads along");
		expect(JSON.stringify(await cli.items("member", "list"))).toContain(
			"Reads along",
		);
		const roles = async () =>
			JSON.stringify(await cli.json("member", "roles", username));
		expect(await roles()).toContain("Viewer");
		await cli.ok("member", "set-roles", username, "--role", "Readers");
		expect(await roles()).toContain("Readers");
		expect(await roles()).not.toContain("Viewer");
		expect((await cli.ok("member", "permissions")).stdout).toContain(
			"projects",
		);
		expect(
			await cli.json(
				"member",
				"check",
				"--checks",
				JSON.stringify([
					{
						action: "projects:read",
						resource: `project/${project.id}`,
					},
				]),
			),
		).toBeTruthy();
		await cli.ok("member", "remove", username, "--yes");
		expect((await cli.ok("member", "list")).stdout).not.toContain(username);

		// Removed, they can ask to be let in again.
		const key = await asUser(playwright, username, async (api) => {
			const created = await api.post(`${API_URL}/users/me/api-keys`, {
				data: { name: "e2e" },
			});
			expect(created.ok(), await created.text()).toBeTruthy();
			return (await created.json()).data.key as string;
		});
		const theirs = new PacaCli({ PACA_API_URL: BASE_URL, PACA_API_KEY: key });
		try {
			await theirs.ok(
				...["--project", project.id, "member", "request"],
				...["--message", "Back again"],
			);
		} finally {
			await theirs.dispose();
		}
		expect(await cli.table("member", "requests")).toEqual([
			expect.objectContaining({
				USERNAME: username,
				NAME: "Morgan Member",
				MESSAGE: "Back again",
			}),
		]);
		await cli.ok("member", "decline", username, "--yes");
		expect(await cli.items("member", "requests")).toEqual([]);

		await cli.ok("role", "delete", "Readers", "--yes");
		expect(await names(cli, "role", "list")).not.toContain("Readers");
	});
});
