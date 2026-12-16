// spec: features/iam/restricted-task-links.feature
// seed: tests/seed.spec.ts
//
// A task's link list names the task at the other end of
// each link. When the caller's role hides that task, the link is still listed
// (the caller can see it exists) but as a bare reference: no title, number,
// status or type, and nothing to open or edit.

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import {
	allow,
	asUser,
	createMember,
	createSprint,
	createTask,
	dataOf,
	openProject,
	projectRoleFrom,
} from "../helpers/iam";

const PREFIX = "E2E_IAMLINKS_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

const SECRET_TITLE = "Internal: supplier price negotiation";

interface LinkItem {
	id: string;
	link_type: string;
	display_link_type: string;
	linked_task: {
		id: string;
		task_number: number;
		title: string;
		status_id?: string | null;
		task_type_id?: string | null;
		restricted: boolean;
	};
}

async function listLinks(
	api: APIRequestContext,
	projectId: string,
	taskId: string,
) {
	const response = await api.get(
		`${API_URL}/projects/${projectId}/tasks/${taskId}/links`,
	);
	expect(response.status()).toBe(200);
	return dataOf<{ items: LinkItem[]; total_count: number }>(response);
}

test.describe("Links to tasks the role hides", () => {
	let projectId: string;
	let publicTask: string;
	let siblingTask: string;
	let secretTask: string;
	let memberName: string;
	let openSprint: string;

	test.beforeEach(async ({ request, context, playwright }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PREFIX);
		await cleanupUsersByPrefix(request, PREFIX);
		await context.clearCookies();

		projectId = await createProject(request, name("P"));
		const open = await createSprint(request, projectId, name("OPEN"));
		const closed = await createSprint(request, projectId, name("CLOSED"));
		openSprint = open;
		publicTask = await createTask(request, projectId, "Public task", open);
		siblingTask = await createTask(request, projectId, "Sibling task", open);
		secretTask = await createTask(request, projectId, SECRET_TITLE, closed);

		for (const [target, type] of [
			[siblingTask, "blocks"],
			[secretTask, "relates_to"],
		] as const) {
			const response = await request.post(
				`${API_URL}/projects/${projectId}/tasks/${publicTask}/links`,
				{ data: { target_task_id: target, link_type: type } },
			);
			expect(response.status(), await response.text()).toBe(201);
		}

		// Reads and writes only the tasks of the open sprint.
		const roleId = await projectRoleFrom(
			request,
			projectId,
			name("ROLE"),
			openProject(projectId, ["tasks:read", "tasks:write"]),
			allow(["tasks:read", "tasks:write"], [`project/${projectId}/task/*`], {
				In: { "task.sprint_id": [open] },
			}),
		);
		const member = await createMember(
			request,
			playwright,
			projectId,
			name("MEMBER"),
			[roleId],
		);
		memberName = member.username;
	});

	test.afterAll(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PREFIX);
		await cleanupUsersByPrefix(request, PREFIX);
	});

	test("the link is listed but the hidden task is a bare reference", async ({
		playwright,
	}) => {
		await asUser(playwright, memberName, async (api) => {
			// The task itself stays hidden.
			const direct = await api.get(
				`${API_URL}/projects/${projectId}/tasks/${secretTask}`,
			);
			expect([403, 404]).toContain(direct.status());

			const { items, total_count } = await listLinks(
				api,
				projectId,
				publicTask,
			);
			expect(total_count).toBe(2);
			expect(items).toHaveLength(2);

			const open = items.find((l) => l.linked_task.id === siblingTask);
			expect(open?.linked_task.restricted).toBe(false);
			expect(open?.linked_task.title).toBe("Sibling task");

			const hidden = items.find((l) => l.linked_task.id === secretTask);
			expect(hidden?.link_type).toBe("relates_to");
			expect(hidden?.display_link_type).toBe("relates_to");
			expect(hidden?.linked_task.restricted).toBe(true);
			expect(hidden?.linked_task.title).toBe("");
			expect(hidden?.linked_task.task_number).toBe(0);
			expect(hidden?.linked_task.status_id ?? null).toBeNull();
			expect(hidden?.linked_task.task_type_id ?? null).toBeNull();
		});
	});

	test("the title never appears anywhere in the response", async ({
		playwright,
	}) => {
		await asUser(playwright, memberName, async (api) => {
			const response = await api.get(
				`${API_URL}/projects/${projectId}/tasks/${publicTask}/links`,
			);
			expect(await response.text()).not.toContain("supplier");
		});
	});

	test("a member cannot link to a task the role hides", async ({
		playwright,
		request,
	}) => {
		await asUser(playwright, memberName, async (api) => {
			const url = `${API_URL}/projects/${projectId}/tasks/${siblingTask}/links`;
			const hidden = await api.post(url, {
				data: { target_task_id: secretTask, link_type: "relates_to" },
			});
			expect(hidden.status()).toBe(403);
			expect(await hidden.text()).not.toContain("supplier");

			// A task that does not exist is refused the same way, so the
			// response cannot be used to probe ids.
			const missing = await api.post(url, {
				data: {
					target_task_id: "00000000-0000-4000-8000-00000000dead",
					link_type: "relates_to",
				},
			});
			expect(missing.status()).toBe(403);
		});
		// Nothing was created: the sibling still has only its link to the public task.
		const { total_count } = await listLinks(request, projectId, siblingTask);
		expect(total_count).toBe(1);
	});

	test("a member can still link to a task the role reads", async ({
		playwright,
		request,
	}) => {
		const extra = await createTask(
			request,
			projectId,
			"Extra task",
			openSprint,
		);
		await asUser(playwright, memberName, async (api) => {
			const response = await api.post(
				`${API_URL}/projects/${projectId}/tasks/${siblingTask}/links`,
				{ data: { target_task_id: extra, link_type: "relates_to" } },
			);
			expect(response.status(), await response.text()).toBe(201);
			expect(
				(await dataOf<{ linked_task: { title: string } }>(response)).linked_task
					.title,
			).toBe("Extra task");
		});
	});

	test("an admin sees the full task in the same link", async ({ request }) => {
		const { items } = await listLinks(request, projectId, publicTask);
		const link = items.find((l) => l.linked_task.id === secretTask);
		expect(link?.linked_task.restricted).toBe(false);
		expect(link?.linked_task.title).toBe(SECRET_TITLE);
	});

	test("the task page shows a locked row, not the title", async ({ page }) => {
		await signIn(page, memberName, RESTRICTED_PASSWORD);
		await page.goto(`${BASE_URL}/projects/${projectId}/tasks/${publicTask}`);

		await expect(page.getByText("Sibling task")).toBeVisible();
		await expect(page.getByText("Restricted task")).toHaveCount(1);
		await expect(page.getByText(SECRET_TITLE)).toHaveCount(0);

		// The locked row opens nothing.
		await page.getByText("Restricted task").click();
		await expect(page).toHaveURL(new RegExp(`/tasks/${publicTask}(\\?.*)?$`));
	});
});
