import { afterEach, describe, expect, it, vi } from "vitest";
import { PacaAPIClient } from "../../api/client.js";

// A mention notifies someone only as a chip, so a description written by an
// agent must turn `@username` into one, and must not turn the chips it read
// with get_task (`@Name (id: ...)`) back into plain text.

const ALICE = {
	id: "11111111-1111-4111-8111-111111111111",
	user_id: "22222222-2222-4222-8222-222222222222",
	member_type: "human",
	username: "alice",
	full_name: "Alice Doe",
};

const ok = (data: unknown) => ({
	ok: true,
	status: 200,
	json: async () => ({ success: true, data }),
	text: async () => "",
});

/** Stubs the API and returns the bodies of the task writes it received. */
function stubAPI(members: () => unknown) {
	const writes: { description: any[] }[] = [];
	const paths: string[] = [];
	vi.stubGlobal(
		"fetch",
		vi.fn(async (url: string, init: RequestInit) => {
			paths.push(`${init.method} ${new URL(url).pathname}`);
			if (init.method === "GET") return members();
			writes.push(JSON.parse(init.body as string));
			return ok({ id: "t1" });
		}),
	);
	return { writes, paths };
}

const client = () =>
	new PacaAPIClient({ apiKey: "k", baseURL: "http://api.test" } as any);

const inline = (write: { description: any[] }) =>
	write.description.flatMap((block) => block.content);

const chip = {
	type: "teamMention",
	props: { id: ALICE.user_id, name: "Alice Doe", avatar: "" },
};

afterEach(() => vi.unstubAllGlobals());

describe("mentions in a task description", () => {
	const write = {
		createTask: (description: string) =>
			client().createTask({ project_id: "p1", title: "T", description }),
		updateTask: (description: string) =>
			client().updateTask("p1", "t1", { description }),
	};

	for (const [name, send] of Object.entries(write)) {
		it(`${name} turns @username of a member into a mention`, async () => {
			const { writes, paths } = stubAPI(() => ok({ items: [ALICE] }));
			await send("@alice please check, and @nobody too");
			expect(paths[0]).toBe("GET /api/v1/projects/p1/members");
			expect(inline(writes[0])).toMatchObject([
				chip,
				{ type: "text", text: " please check, and @nobody too" },
			]);
		});

		it(`${name} keeps a mention as get_task shows it`, async () => {
			const { writes } = stubAPI(() => ok({ items: [ALICE] }));
			await send(`Ask @Alice Doe (id: ${ALICE.user_id}) first`);
			expect(inline(writes[0])).toMatchObject([
				{ type: "text", text: "Ask " },
				chip,
				{ type: "text", text: " first" },
			]);
		});

		it(`${name} finds mentions in table cells`, async () => {
			const { writes } = stubAPI(() => ok({ items: [ALICE] }));
			await send(
				`| Who | What |\n| --- | --- |\n| @Alice Doe (id: ${ALICE.user_id}) | review |`,
			);
			const [table] = writes[0].description as any[];
			expect(table.type).toBe("table");
			const cells = table.content.rows[1].cells.map(
				(cell: any) => cell.content ?? cell,
			);
			expect(cells[0]).toMatchObject([chip]);
			expect(cells[1]).toMatchObject([{ type: "text", text: "review" }]);
		});

		it(`${name} saves the text as written when the members can't be read`, async () => {
			const { writes } = stubAPI(() => ({
				ok: false,
				status: 403,
				statusText: "Forbidden",
				text: async () => "{}",
			}));
			await send("@alice please check");
			expect(inline(writes[0])).toMatchObject([
				{ type: "text", text: "@alice please check" },
			]);
		});

		it(`${name} doesn't read the members when nothing is mentioned`, async () => {
			const { paths } = stubAPI(() => ok({ items: [ALICE] }));
			await send("plain text");
			expect(paths).toHaveLength(1);
		});
	}
});
