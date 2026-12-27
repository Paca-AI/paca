// spec: features/cli/file.feature
//
// Every `file` and `workspace-file` command. Both work on a tree of folders and
// files with a trash, so one scenario runs on each. Uploads go straight to
// object storage, as the server tells the CLI to.

import fs from "node:fs";
import path from "node:path";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import { newRunId } from "../helpers/e2e-api";
import type { PacaCli } from "../helpers/paca-cli";

interface Node {
	id: string;
	name: string;
}

/** Runs the whole life of a file in the tree `area` names: "file" or "workspace-file". */
async function lifeOfAFile(cli: PacaCli, area: string) {
	const run = newRunId();
	const bytes = Buffer.from(Array.from({ length: 2048 }, (_, i) => i % 251));
	const name = `data-${run}.bin`;
	fs.writeFileSync(path.join(cli.home, name), bytes);

	const folder = await cli.json<Node>(area, "mkdir", "--name", `In-${run}`);
	await cli.ok(area, "upload", name, "--parent", folder.id);
	const listed = () =>
		cli.items<Node>(area, "list", "--parent", folder.id, "--all");
	const file = (await listed()).find((node) => node.name === name);
	const id = file?.id ?? "";
	expect(id, "the uploaded file").toBeTruthy();
	expect(await cli.table(area, "list", "--parent", folder.id)).toEqual([
		expect.objectContaining({ NAME: name, SIZE: "2048", ID: id }),
	]);

	expect(await cli.json(area, "view", id)).toMatchObject({ name });
	expect(JSON.stringify(await cli.json(area, "path", id))).toContain(
		`In-${run}`,
	);
	const { url } = await cli.json<{ url: string }>(area, "url", id);
	expect(url).toContain("http");
	await cli.ok(area, "relations", id);
	await cli.ok(area, "download", id, "--output", "copy.bin");
	expect(fs.readFileSync(path.join(cli.home, "copy.bin"))).toEqual(bytes);

	const names = async (which: string) =>
		(await cli.items<Node>(area, which)).map((node) => node.name);
	await cli.ok(area, "star", id, "--starred", "true");
	expect(await names("starred")).toContain(name);
	await cli.ok(area, "star", id, "--starred", "false");
	expect(await names("starred")).not.toContain(name);
	await cli.ok(area, "opened", id);
	expect(await names("recent")).toContain(name);

	await cli.ok(area, "edit", id, "--name", `renamed-${run}.bin`);
	await cli.ok(area, "edit", id, "--move");
	expect(await listed()).toEqual([]);

	await cli.ok(area, "trash", id, "--yes");
	expect(await names("trashed")).toContain(`renamed-${run}.bin`);
	await cli.ok(area, "restore", id);
	expect(await names("trashed")).not.toContain(`renamed-${run}.bin`);
	await cli.ok(area, "trash", id, "--yes");
	await cli.ok(area, "purge", id, "--yes");
	await cli.refused(/404|not found/i, area, "view", id);
	await cli.ok(area, "trash", folder.id, "--yes");
	await cli.ok(area, "purge", folder.id, "--yes");
}

test.describe("Files from the terminal", () => {
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "F");
	});

	test("a project's files go up, move, and come down unchanged", async ({
		cli,
	}) => {
		await newProject(cli, "F");
		await lifeOfAFile(cli, "file");
	});

	test("the workspace's files do too", async ({ cli }) => {
		await lifeOfAFile(cli, "workspace-file");
		expect(JSON.stringify(await cli.json("workspace-file", "roots"))).toContain(
			"{",
		);
	});
});
