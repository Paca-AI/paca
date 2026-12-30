import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { AttachmentsSection } from "./attachments-section";

const get = vi.fn();
const post = vi.fn();
vi.mock("@/lib/api-client", () => ({
	apiClient: {
		instance: {
			get: (...a: unknown[]) => get(...a),
			post: (...a: unknown[]) => post(...a),
		},
	},
}));

const BASE = "/projects/p1/tasks/t1/attachments";
const FOLDERS = [
	{ id: "designs", parent_id: "root", name: "Designs", file_count: 1 },
	{ id: "old", parent_id: "designs", name: "Old", file_count: 0 },
];
const file = (id: string) => ({
	id,
	task_id: "t1",
	file_id: id,
	created_at: "2026-01-01T00:00:00.000Z",
	file: {
		id,
		file_name: `${id}.txt`,
		content_type: "text/plain",
		file_size: 5,
		created_at: "2026-01-01T00:00:00.000Z",
	},
});

/** Answers the two list calls; `files` maps a folder id ("all" without one). */
function serve(
	folders: { root_id: string | null; folders: typeof FOLDERS } | Error,
	files: Record<string, string[]>,
) {
	get.mockImplementation(async (url: string, config) => {
		if (url === `${BASE}/folders`) {
			if (folders instanceof Error) throw folders;
			return { data: { data: folders } };
		}
		const items = (files[config?.params?.folder_id ?? "all"] ?? []).map(file);
		return {
			data: {
				data: {
					items,
					page_size: 30,
					next_cursor: null,
					total_count: items.length,
				},
			},
		};
	});
}

function show(canEdit = true) {
	const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	return render(
		<QueryClientProvider client={qc}>
			<AttachmentsSection projectId="p1" taskId="t1" canEdit={canEdit} />
		</QueryClientProvider>,
	);
}

const folderRow = (name: string) =>
	screen.findByRole("button", { name: new RegExp(`^${name}\\s*\\d+ file`) });

describe("AttachmentsSection folders", () => {
	beforeEach(() => {
		get.mockReset();
		post.mockReset();
	});

	it("lists a folder next to the files outside of it, closed", async () => {
		serve(
			{ root_id: "root", folders: FOLDERS },
			{ root: ["plan"], designs: ["logo"] },
		);
		show();

		expect(await folderRow("Designs")).toHaveAttribute(
			"aria-expanded",
			"false",
		);
		expect(await screen.findByText("plan.txt")).toBeInTheDocument();
		expect(screen.queryByText("logo.txt")).not.toBeInTheDocument();
		expect(screen.queryByText("Old")).not.toBeInTheDocument();
	});

	it("shows a folder's files and folders once it is opened", async () => {
		serve({ root_id: "root", folders: FOLDERS }, { designs: ["logo"] });
		show();

		await userEvent.click(await folderRow("Designs"));
		expect(await screen.findByText("logo.txt")).toBeInTheDocument();
		await userEvent.click(await folderRow("Old"));
		expect(
			await screen.findByText("This folder is empty."),
		).toBeInTheDocument();
	});

	it("lists every file when the folders cannot be loaded", async () => {
		serve(new Error("down"), { all: ["plan", "logo"] });
		show();

		expect(await screen.findByText("plan.txt")).toBeInTheDocument();
		expect(screen.getByText("logo.txt")).toBeInTheDocument();
	});

	it("makes a folder at the top and inside another one", async () => {
		serve({ root_id: "root", folders: FOLDERS }, {});
		post.mockResolvedValue({ data: { data: FOLDERS[0] } });
		show();

		const create = async (button: string, name: string) => {
			await userEvent.click(
				await screen.findByRole("button", { name: button }),
			);
			await userEvent.type(await screen.findByLabelText("Folder name"), name);
			await userEvent.click(screen.getByRole("button", { name: "Create" }));
			await waitFor(() =>
				expect(screen.queryByLabelText("Folder name")).not.toBeInTheDocument(),
			);
		};
		await create("New folder", "Offers");
		expect(post).toHaveBeenLastCalledWith(`${BASE}/folders`, {
			name: "Offers",
			parent_id: undefined,
		});
		await create("New folder in Designs", "Icons");
		expect(post).toHaveBeenLastCalledWith(`${BASE}/folders`, {
			name: "Icons",
			parent_id: "designs",
		});
	});

	it("uploads into the folder it was asked for, then to the top again", async () => {
		serve({ root_id: "root", folders: FOLDERS }, {});
		post.mockRejectedValue(new Error("stop after the first call"));
		const { container } = show();
		const input = () =>
			container.querySelector('input[type="file"]') as HTMLInputElement;
		const pick = async (button: string) => {
			post.mockClear();
			await userEvent.click(
				await screen.findByRole("button", { name: button }),
			);
			fireEvent.change(input(), {
				target: { files: [new File(["hi"], "a.txt", { type: "text/plain" })] },
			});
			await waitFor(() => expect(post).toHaveBeenCalled());
			return post.mock.calls[0];
		};

		expect(await pick("Upload to Designs")).toEqual([
			`${BASE}/initiate-upload`,
			expect.objectContaining({ file_name: "a.txt", folder_id: "designs" }),
		]);
		expect((await pick("Upload attachment"))[1].folder_id).toBeUndefined();
	});

	it("uploads files dropped on a folder into it", async () => {
		serve({ root_id: "root", folders: FOLDERS }, {});
		post.mockRejectedValue(new Error("stop after the first call"));
		show();

		fireEvent.drop(await folderRow("Designs"), {
			dataTransfer: { types: ["Files"], files: [new File(["hi"], "b.txt")] },
		});
		await waitFor(() =>
			expect(post).toHaveBeenCalledWith(
				`${BASE}/initiate-upload`,
				expect.objectContaining({ file_name: "b.txt", folder_id: "designs" }),
			),
		);
	});

	it("takes files dropped anywhere in an open folder, the innermost one first", async () => {
		serve({ root_id: "root", folders: FOLDERS }, {});
		post.mockRejectedValue(new Error("stop after the first call"));
		show();
		await userEvent.click(await folderRow("Designs"));
		await userEvent.click(await folderRow("Old"));

		const target = await screen.findByText("This folder is empty.");
		const dataTransfer = {
			types: ["Files"],
			files: [new File(["x"], "c.txt")],
		};
		// false: the page handled it, so the browser does not open the file.
		expect(fireEvent.dragOver(target, { dataTransfer })).toBe(false);
		expect(fireEvent.drop(target, { dataTransfer })).toBe(false);
		await waitFor(() => expect(post).toHaveBeenCalled());
		expect(post.mock.calls.map((c) => c[1].folder_id)).toEqual(["old"]);
	});

	it("says when a folder's files cannot be loaded, and tries again", async () => {
		serve({ root_id: "root", folders: FOLDERS }, { designs: ["logo"] });
		const answer = get.getMockImplementation() as (...a: unknown[]) => unknown;
		get.mockImplementation(async (url, config) => {
			if (config?.params?.folder_id === "designs") throw new Error("down");
			return answer(url, config);
		});
		show();
		await userEvent.click(await folderRow("Designs"));

		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Couldn't load these files.",
		);
		get.mockImplementation(answer);
		await userEvent.click(screen.getByRole("button", { name: "Retry" }));
		expect(await screen.findByText("logo.txt")).toBeInTheDocument();
		expect(screen.queryByRole("alert")).not.toBeInTheDocument();
	});

	it("offers no changes to someone who may only read", async () => {
		serve({ root_id: "root", folders: FOLDERS }, { designs: ["logo"] });
		show(false);

		await userEvent.click(await folderRow("Designs"));
		expect(await screen.findByText("logo.txt")).toBeInTheDocument();
		for (const name of [/^New folder/, /^Upload/, /^Delete/]) {
			expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
		}
	});
});
