// spec: features/cli/doc.feature
//
// Every `doc` command: folders, documents by id and by path, Markdown in and
// out, comments, versions, pictures and search. `edit`, `grep`, `pull` and
// `push` run the MCP server on this computer.

import fs from "node:fs";
import path from "node:path";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import type { PacaCli } from "../helpers/paca-cli";

const PIXEL = Buffer.from(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNoAAAAggCBd81ytgAAAABJRU5ErkJggg==",
	"base64",
);

const markdown = async (cli: PacaCli, doc: string) =>
	(await cli.ok("doc", "read", doc)).stdout;

test.describe("Documents from the terminal", () => {
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "D");
	});

	test("are filed in folders, written, searched and deleted", async ({
		cli,
	}) => {
		await newProject(cli, "D");
		const folder = await cli.json<{ id: string }>(
			"doc",
			"folder",
			"create",
			"--name",
			"Guides",
		);
		const inner = await cli.json<{ id: string }>(
			"doc",
			"folder",
			"create",
			"--name",
			"Draft",
			"--parent",
			folder.id,
		);
		await cli.ok("doc", "folder", "edit", inner.id, "--name", "Ops");
		// A level at a time: the top, then what is in a folder.
		expect(await cli.table("doc", "folder", "list")).toEqual([
			{ NAME: "Guides", PARENT: "-", ID: folder.id },
		]);
		expect(
			await cli.table("doc", "folder", "list", "--parent", folder.id),
		).toEqual([{ NAME: "Ops", PARENT: "Guides", ID: inner.id }]);
		expect(
			JSON.stringify(await cli.json("doc", "folder", "path", inner.id)),
		).toContain("Guides");

		const doc = await cli.json<{ id: string }>(
			"doc",
			"create",
			"--title",
			"Deploy",
			"--folder",
			inner.id,
			"--content",
			"Run the release script.",
		);
		expect(await cli.table("doc", "list")).toContainEqual(
			expect.objectContaining({
				TITLE: "Deploy",
				FOLDER: "Guides/Ops",
				ID: doc.id,
			}),
		);
		await cli.ok("doc", "set", doc.id, "--title", "Deploying");
		expect(await cli.json("doc", "view", doc.id)).toMatchObject({
			title: "Deploying",
		});
		expect(await markdown(cli, "Guides/Ops/Deploying")).toContain(
			"Run the release script.",
		);
		expect((await cli.ok("doc", "export", doc.id)).stdout).toContain(
			"Run the release script.",
		);
		expect(
			JSON.stringify(await cli.json("doc", "search", "--q", "release")),
		).toContain(doc.id);
		expect(
			JSON.stringify(await cli.json("doc", "batch", "--id", doc.id)),
		).toContain("release");
		expect(JSON.stringify(await cli.json("doc", "changes"))).toContain(doc.id);

		await cli.ok(
			"doc",
			"edit",
			doc.id,
			"--old",
			"release script",
			"--new",
			"deploy script",
		);
		expect(await markdown(cli, doc.id)).toContain("deploy script");
		expect((await cli.ok("doc", "grep", "deploy script")).stdout).toContain(
			"deploy script",
		);
		const file = path.join(cli.home, "new.md");
		fs.writeFileSync(file, "Second version.\n");
		await cli.ok("doc", "write", "Guides/Ops/Deploying", "--file", file);
		const versions = await cli.items("doc", "history", "list", doc.id);
		expect(versions.length).toBeGreaterThan(0);
		expect(
			await cli.json("doc", "history", "view", doc.id, versions[0].id),
		).toBeTruthy();

		await cli.ok("doc", "pull", "--dir", "mirror");
		const mirrored = fs
			.readdirSync(path.join(cli.home, "mirror"), { recursive: true })
			.map(String)
			.find((name) => name.endsWith("Deploying.md"));
		const copy = path.join("mirror", mirrored ?? "missing");
		fs.appendFileSync(path.join(cli.home, copy), "\nPushed back.\n");
		await cli.ok("doc", "push", copy);
		expect(await markdown(cli, doc.id)).toContain("Pushed back.");

		await cli.ok("doc", "delete", doc.id, "--yes");
		await cli.ok("doc", "folder", "delete", inner.id, "--yes");
		await cli.ok("doc", "folder", "delete", folder.id, "--yes");
		expect(await cli.items("doc", "list")).toEqual([]);
		expect(await cli.items("doc", "folder", "list")).toEqual([]);
	});

	test("are commented on and hold pictures", async ({ cli }) => {
		await newProject(cli, "D");
		const doc = await cli.json<{ id: string }>(
			"doc",
			"create",
			"--title",
			"Notes",
		);
		const comment = await cli.json<{ id: string }>(
			"doc",
			"comment",
			"add",
			doc.id,
			"--body",
			"First thought",
		);
		await cli.ok(
			"doc",
			"comment",
			"edit",
			doc.id,
			comment.id,
			"--body",
			"Second thought",
		);
		const activity = async () =>
			JSON.stringify(await cli.json("doc", "activity", doc.id));
		expect(await activity()).toContain("Second thought");
		expect(await cli.table("doc", "activity", doc.id)).toContainEqual(
			expect.objectContaining({ WHO: "Admin", ID: comment.id }),
		);
		await cli.ok("doc", "comment", "delete", doc.id, comment.id, "--yes");
		expect(await activity()).not.toContain("Second thought");

		fs.writeFileSync(path.join(cli.home, "pixel.png"), PIXEL);
		const image = await cli.json<{ id: string }>(
			"doc",
			"image",
			"upload",
			doc.id,
			"pixel.png",
		);
		const { url } = await cli.json<{ url: string }>(
			"doc",
			"image",
			"url",
			doc.id,
			image.id,
		);
		expect(url).toContain("http");
		await cli.ok("doc", "image", "delete", doc.id, image.id, "--yes");
		await cli.refused(
			/404|not found/i,
			"doc",
			"image",
			"url",
			doc.id,
			image.id,
		);
	});
});
