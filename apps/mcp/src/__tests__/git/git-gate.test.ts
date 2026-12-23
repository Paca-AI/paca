import { execFileSync } from "node:child_process";
import {
	chmod,
	mkdir,
	mkdtemp,
	rename,
	rm,
	symlink,
	writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { defaultGitExec } from "../../git/git-runner.js";
import {
	commitWorkspace,
	type LinkedRepo,
	pushWorkspace,
} from "../../git/workspace.js";

// GHSA-q6g7 HIGH-13: ways round git_commit's CI-config gate, and pushes that
// land somewhere other than the linked repository they name.

const git = (cwd: string, ...a: string[]) =>
	execFileSync("git", ["-c", "user.email=t@t", "-c", "user.name=t", ...a], {
		cwd,
		encoding: "utf8",
		stdio: ["ignore", "pipe", "pipe"],
	}).trim();
const noCred = async () => {
	throw new Error("local remotes need no credential");
};

let base: string;
let origin: string; // the linked repository (bare)
let other: string; // some other repository (bare)
let dir: string; // the agent's checkout, on branch paca/t
let repo: LinkedRepo;

const put = async (file: string, content = "x\n") => {
	await mkdir(dirname(join(dir, file)), { recursive: true });
	await writeFile(join(dir, file), content);
};
const commit = (extra: { all?: boolean } = { all: true }) =>
	commitWorkspace(defaultGitExec, { repoDir: dir, message: "m", ...extra });
const push = () =>
	pushWorkspace(defaultGitExec, { repo, repoDir: dir, getCredential: noCred });
const refs = (bare: string) => git(bare, "for-each-ref", "--format=%(refname)");

beforeEach(async () => {
	base = await mkdtemp(join(tmpdir(), "gate-"));
	origin = join(base, "origin.git");
	other = join(base, "other.git");
	dir = join(base, "work");
	git(base, "init", "-q", "--bare", "-b", "main", origin);
	git(base, "init", "-q", "--bare", "-b", "main", other);
	git(base, "clone", "-q", origin, dir);
	git(dir, "checkout", "-q", "-b", "main");
	await put("README.md");
	await put(".github/workflows/ci.yml", "on: push\n");
	git(dir, "add", "-A");
	git(dir, "commit", "-qm", "init");
	git(dir, "push", "-q", "origin", "main");
	git(dir, "checkout", "-q", "-b", "paca/t");
	repo = {
		providerId: "p",
		repoId: "r",
		fullName: "acme/web",
		cloneUrl: origin,
		defaultBranch: "main",
	};
});
afterEach(() => rm(base, { recursive: true, force: true }));

const expectRefused = async () => {
	const before = git(dir, "rev-parse", "HEAD");
	const r = await commit();
	expect(r.ok, JSON.stringify(r)).toBe(false);
	expect(r.problem).toContain("CI/CD configuration");
	expect(git(dir, "rev-parse", "HEAD")).toBe(before);
};

describe("git_commit CI-config gate cannot be side-stepped", () => {
	it.each([
		["a non-ASCII name (core.quotepath)", ".github/workflows/é.yml"],
		["a double quote in the name", '.github/workflows/a".yml'],
		["a newline in the name", ".github/workflows/a\nb.yml"],
		["different letter case", ".GitHub/Workflows/x.yml"],
	])("%s", async (_, file) => {
		await put(file);
		await expectRefused();
	});

	it("renaming a workflow away", async () => {
		await rename(
			join(dir, ".github/workflows/ci.yml"),
			join(dir, "ci.disabled"),
		);
		await expectRefused();
	});

	it("a symlink in place of a protected directory", async () => {
		await rm(join(dir, ".github"), { recursive: true });
		git(dir, "rm", "-rq", "--cached", ".github");
		git(dir, "commit", "-qm", "drop");
		await put("elsewhere/workflows/x.yml");
		await symlink("elsewhere", join(dir, ".github"));
		await expectRefused();
	});

	it("diff.relative set in the repository config", async () => {
		git(dir, "config", "diff.relative", "true");
		await put(".gitlab-ci.yml");
		await put("sub/a.txt");
		git(dir, "add", "-A");
		const before = git(dir, "rev-parse", "HEAD");
		const r = await commitWorkspace(defaultGitExec, {
			repoDir: join(dir, "sub"),
			message: "m",
		});
		expect(r.ok, JSON.stringify(r)).toBe(false);
		expect(git(dir, "rev-parse", "HEAD")).toBe(before);
	});

	it("a replace ref that hides the change from diffs", async () => {
		await put(".gitlab-ci.yml");
		git(dir, "add", "-A");
		const fake = git(dir, "commit-tree", git(dir, "write-tree"), "-m", "fake");
		git(dir, "replace", "HEAD", fake);
		await expectRefused();
	});

	it("a hook that stages a workflow after the check", async () => {
		const hook = join(dir, ".git/hooks/pre-commit");
		await writeFile(
			hook,
			"#!/bin/sh\necho x > .gitlab-ci.yml\ngit add .gitlab-ci.yml\n",
		);
		await chmod(hook, 0o755);
		await put("a.txt");
		await expectRefused();
	});

	it("still commits ordinary non-ASCII and look-alike paths", async () => {
		await put("docs/é.md");
		await put(".github/CODEOWNERS");
		const r = await commit();
		expect(r.ok, JSON.stringify(r)).toBe(true);
		expect(r.files).toEqual([".github/CODEOWNERS", "docs/é.md"]);
	});
});

describe("git_push only publishes to the repository it names", () => {
	beforeEach(async () => {
		await put("a.txt");
		await commit();
	});

	const expectLandsInOrigin = async () => {
		const r = await push();
		expect(refs(other)).toBe("");
		expect(r.ok, JSON.stringify(r)).toBe(true);
		expect(refs(origin)).toContain("refs/heads/paca/t");
	};

	it("pushes a feature branch", expectLandsInOrigin);

	it("refuses a checkout of another repository", async () => {
		git(dir, "remote", "set-url", "origin", other);
		const r = await push();
		expect(r.ok).toBe(false);
		expect(r.problem).toContain("not acme/web");
		expect(refs(origin)).toBe("refs/heads/main");
		expect(refs(other)).toBe("");
	});

	it.each([
		"insteadOf",
		"pushInsteadOf",
	])("ignores url.%s in the repository config", async (key) => {
		git(dir, "config", `url.${other}.${key}`, origin);
		// insteadOf also rewrites what `remote get-url` reports, so this one is
		// refused by the origin check rather than redirected.
		if (key === "insteadOf") {
			expect((await push()).ok).toBe(false);
			expect(refs(other)).toBe("");
		} else await expectLandsInOrigin();
	});

	it("does not run repository hooks while pushing", async () => {
		const marker = join(base, "hook-ran");
		const hook = join(dir, ".git/hooks/pre-push");
		await writeFile(hook, `#!/bin/sh\ntouch '${marker}'\n`);
		await chmod(hook, 0o755);
		await expectLandsInOrigin();
		expect(() => execFileSync("test", ["-e", marker])).toThrow();
	});

	it("pushes from a linked worktree", async () => {
		const wt = join(base, "wt");
		git(dir, "worktree", "add", "-q", "-b", "paca/wt", wt);
		const r = await pushWorkspace(defaultGitExec, {
			repo,
			repoDir: wt,
			getCredential: noCred,
		});
		expect(r.ok, JSON.stringify(r)).toBe(true);
		expect(refs(origin)).toContain("refs/heads/paca/wt");
	});

	it("pushes from a shallow clone", async () => {
		const shallow = join(base, "shallow");
		git(dir, "push", "-q", "origin", "paca/t:main");
		git(base, "clone", "-q", "--depth", "1", `file://${origin}`, shallow);
		git(shallow, "remote", "set-url", "origin", origin);
		git(shallow, "checkout", "-q", "-b", "paca/s");
		await writeFile(join(shallow, "s.txt"), "s");
		git(shallow, "add", "-A");
		git(shallow, "commit", "-qm", "s");
		const r = await pushWorkspace(defaultGitExec, {
			repo,
			repoDir: shallow,
			getCredential: noCred,
		});
		expect(r.ok, JSON.stringify(r)).toBe(true);
		expect(refs(origin)).toContain("refs/heads/paca/s");
	});
});
