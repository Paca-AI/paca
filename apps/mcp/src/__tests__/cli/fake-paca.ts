import { type RunOptions, runCommandLine } from "./fake-context.js";
import {
	type FakeAnswer,
	type FakeRequest,
	failure,
	ok,
	startServer,
} from "./fake-server.js";

/** A readable UUID for each kind of thing and number. */
export const uuid = (kind: number, n: number) =>
	`${String(kind).repeat(8)}-0000-4000-8000-${String(n).padStart(12, "0")}`;

export const PROJECT = {
	id: uuid(1, 1),
	name: "Web shop",
	description: "",
	task_id_prefix: "WEB",
};
export const NO_PREFIX = {
	...PROJECT,
	id: uuid(1, 2),
	name: "Ideas",
	task_id_prefix: "",
};
export const STATUSES = [
	{ id: uuid(2, 1), name: "To do", category: "todo", is_default: true },
	{ id: uuid(2, 2), name: "In progress", category: "inprogress" },
	{ id: uuid(2, 3), name: "Done", category: "done" },
];
export const TYPES = [
	{ id: uuid(3, 1), name: "Task" },
	{ id: uuid(3, 2), name: "Bug" },
];
export const SPRINTS = [
	{
		id: uuid(4, 1),
		name: "Sprint 1",
		status: "active",
		start_date: "2026-01-05T00:00:00Z",
		end_date: null,
	},
];
const member = (
	n: number,
	username: string,
	full_name: string,
	kind: string,
) => ({
	id: uuid(5, n),
	user_id: uuid(6, n),
	username,
	full_name,
	member_type: kind,
});
export const MEMBERS = [
	member(1, "sam", "Sam Lee", "human"),
	member(2, "anna", "Anna Kim", "human"),
	member(3, "helper", "Helper", "agent"),
];

export const makeTask = (n: number, fields: object = {}) => ({
	id: uuid(7, n),
	project_id: PROJECT.id,
	task_number: n,
	title: `Task ${n}`,
	status_id: STATUSES[0].id as string | undefined,
	task_type_id: TYPES[0].id,
	assignee_ids: [] as string[],
	importance: 0,
	tags: [] as string[],
	custom_fields: {},
	version: 1,
	...fields,
});
export type FakeTask = ReturnType<typeof makeTask>;

/** A Paca server with one project's worth of data. `answer` can answer a
 *  request instead; what it leaves undefined goes on to the data. */
export async function startPaca(
	tasks: FakeTask[] = [],
	answer: (req: FakeRequest) => FakeAnswer | undefined = () => undefined,
) {
	const page = (items: unknown[], query: URLSearchParams) => {
		const size = Number(query.get("page_size"));
		const start = Number(query.get("cursor") ?? 0);
		const end = start + size;
		return ok({
			items: items.slice(start, end),
			next_cursor: end < items.length ? String(end) : null,
			total_count: items.length,
		});
	};

	const data = (req: FakeRequest): FakeAnswer | undefined => {
		const { method, query } = req;
		const path = req.path.replace("/api/v1", "");
		if (method !== "GET") return undefined;
		if (path === "/users/me")
			return ok({ id: uuid(6, 1), username: "sam", full_name: "Sam Lee" });
		if (path === "/projects")
			return ok({ items: [PROJECT, NO_PREFIX], total: 2 });
		const byKey = /^\/tasks\/by-key\/WEB-(\d+)$/.exec(path);
		if (byKey) {
			const task = tasks.find((t) => t.task_number === Number(byKey[1]));
			return task ? ok(task) : failure(403, "FORBIDDEN", "forbidden");
		}
		const [, project, rest] = /^\/projects\/([^/]+)(.*)$/.exec(path) ?? [];
		if (rest === "")
			return ok([PROJECT, NO_PREFIX].find((p) => p.id === project));
		if (rest === "/task-statuses") return ok({ items: STATUSES });
		if (rest === "/task-types") return ok({ items: TYPES });
		if (rest === "/sprints") return page(SPRINTS, query);
		if (rest === `/sprints/${SPRINTS[0].id}`) return ok(SPRINTS[0]);
		if (rest === "/members") {
			const ids = query.get("ids")?.split(",");
			return page(
				MEMBERS.filter(
					(m) => !ids || ids.includes(m.id) || ids.includes(m.user_id),
				),
				query,
			);
		}
		if (rest === "/tasks") {
			const statuses = query.get("status_ids")?.split(",");
			return page(
				tasks
					.filter((t) =>
						query.get("group_by") === "status"
							? query.get("group_key") === "__none" && !t.status_id
							: !statuses || statuses.includes(t.status_id ?? ""),
					)
					.map((t) =>
						query.get("include") === "assignees"
							? {
									...t,
									assignees: MEMBERS.filter((m) =>
										t.assignee_ids.includes(m.id),
									),
								}
							: t,
					),
				query,
			);
		}
		const task = tasks.find(
			(t) =>
				rest === `/tasks/${t.id}` ||
				rest === `/tasks/by-number/${t.task_number}`,
		);
		return task && ok({ ...task, project_id: project });
	};

	const server = await startServer((req) => answer(req) ?? data(req));
	return {
		...server,
		/** The queries that list tasks. */
		taskQueries: () =>
			server.requests
				.filter(
					({ method, path }) => method === "GET" && path.endsWith("/tasks"),
				)
				.map(({ query }) => query),
		/** Runs a command against this server. */
		run: (argv: string[], opts: RunOptions = {}) =>
			runCommandLine(argv, {
				...opts,
				env: {
					XDG_CONFIG_HOME: "/nonexistent",
					PACA_API_URL: server.url,
					PACA_API_KEY: "k",
					...opts.env,
				},
			}),
	};
}
