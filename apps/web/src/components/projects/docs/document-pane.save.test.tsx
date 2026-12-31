import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	configure,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { createRef, forwardRef, useImperativeHandle } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const m = vi.hoisted(() => ({
	updateDocument: vi.fn(),
	getDocument: vi.fn(),
	toastAdd: vi.fn((_toast: unknown) => `toast-${++m.toastSeq.n}`),
	toastSeq: { n: 0 },
	hasChanges: { on: true },
	blocker: { opts: {} as { disabled?: boolean }, state: { status: "idle" } },
	toastClose: vi.fn(),
	editorBlocks: vi.fn(),
	isPeerSave: vi.fn(() => false),
	announceSaved: vi.fn(),
	saveFailed: vi.fn(),
	copyToClipboard: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
	useNavigate: () => vi.fn(),
	useBlocker: (opts: { disabled?: boolean }) => {
		m.blocker.opts = opts;
		return m.blocker.state;
	},
}));
vi.mock("@/components/ui/toast", () => ({
	toast: { add: m.toastAdd, close: m.toastClose },
}));
vi.mock("@/lib/clipboard", () => ({ copyToClipboard: m.copyToClipboard }));
vi.mock("@/hooks/use-project-permissions", () => ({
	useProjectPermissions: () => ({
		hasProjectPermission: (p: string) => p === "docs:write",
	}),
}));
vi.mock("@/lib/project-api", () => ({
	projectQueryOptions: () => ({
		queryKey: ["project"],
		queryFn: async () => ({ name: "P" }),
	}),
}));
vi.mock("@/lib/files-api", () => ({
	fileNodePathQueryOptions: () => ({
		queryKey: ["file-path"],
		queryFn: async () => [],
	}),
}));
vi.mock("@/lib/doc-api", async (orig) => ({
	...(await orig<typeof import("@/lib/doc-api")>()),
	getDocument: m.getDocument,
	// The real one calls its own getDocument, which the mock cannot reach.
	docQueryOptions: (projectId: string, docId: string) => ({
		queryKey: ["projects", projectId, "docs", docId],
		queryFn: () => m.getDocument(projectId, docId),
	}),
	updateDocument: m.updateDocument,
}));
vi.mock("./doc-activity-pane", () => ({ DocActivityPane: () => null }));
vi.mock("./managed-copy-banner", () => ({
	ManagedCopyBanner: (props: { canWrite: boolean }) =>
		props.canWrite ? <button type="button">Lock</button> : null,
}));
vi.mock("./doc-editor", () => ({
	DocEditor: forwardRef(function FakeEditor(
		props: {
			editable?: boolean;
			content?: unknown;
			onSave?: (b: unknown[] | null) => void;
			onEdit?: () => void;
		},
		ref,
	) {
		useImperativeHandle(ref, () => ({
			save: () => {
				if (!m.hasChanges.on) return false;
				props.onSave?.(m.editorBlocks() as unknown[]);
				return true;
			},
			blocks: m.editorBlocks,
			isPeerSave: m.isPeerSave,
			announceSaved: m.announceSaved,
			saveFailed: m.saveFailed,
		}));
		return (
			<>
				<div data-testid="editor" data-editable={String(!!props.editable)}>
					{JSON.stringify(props.content)}
				</div>
				<button type="button" onClick={() => props.onEdit?.()}>
					type-now
				</button>
			</>
		);
	}),
}));

import { DocumentPane, type LeaveDocument } from "./document-pane";

// The first render is slow on a busy machine.
configure({ asyncUtilTimeout: 4000 });

const para = (text: string) => ({
	type: "paragraph",
	props: {},
	content: [{ type: "text", text, styles: {} }],
	children: [],
});
const doc = (content: unknown[], hash: string) => ({
	id: "d",
	project_id: "p",
	title: "T",
	content,
	content_hash: hash,
	position: 0,
	created_at: "",
	updated_at: "",
	source_locked: false,
});

function renderPane(
	docId = "d",
	props: Partial<Parameters<typeof DocumentPane>[0]> = {},
) {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	const ui = (id: string) => (
		<QueryClientProvider client={qc}>
			<DocumentPane projectId="p" docId={id} {...props} />
		</QueryClientProvider>
	);
	const view = render(ui(docId));
	return { ...view, qc, switchTo: (id: string) => view.rerender(ui(id)) };
}

/** Opens the document for editing. */
async function clickEdit() {
	const button = await screen.findByRole("button", { name: "Edit" });
	await act(async () => button.click());
}
/** Saves and stays in the editor. */
async function clickSave() {
	await act(async () => {
		fireEvent.keyDown(window, { key: "s", ctrlKey: true });
	});
}
const clickButton = (name: string) =>
	act(async () => screen.getByRole("button", { name }).click());
const editable = () => screen.getByTestId("editor").dataset.editable;

describe("DocumentPane content save", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		m.toastSeq.n = 0;
		m.hasChanges.on = true;
		m.blocker.state = { status: "idle" };
		m.getDocument.mockResolvedValue(doc([para("a")], "h0"));
	});

	it("sends the loaded content hash, then the one the save returned", async () => {
		m.editorBlocks.mockReturnValue([para("ab")]);
		m.updateDocument
			.mockResolvedValueOnce(doc([para("ab")], "h1"))
			.mockResolvedValueOnce(doc([para("ab")], "h2"));
		renderPane();
		await clickEdit();
		await clickSave();
		// Saves are ignored while one is in flight.
		await screen.findByText("Saved");
		await clickSave();
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(2));
		expect(m.updateDocument.mock.calls.map((c) => c[3])).toEqual([
			{ ifMatch: "h0" },
			{ ifMatch: "h1" },
		]);
		expect(m.announceSaved).toHaveBeenCalledWith("h1");
	});

	it("does not overwrite an outside write: it warns and keeps the person's text", async () => {
		m.editorBlocks.mockReturnValue([para("mine")]);
		m.updateDocument.mockRejectedValueOnce({ response: { status: 412 } });
		m.getDocument
			.mockResolvedValueOnce(doc([para("a")], "h0"))
			.mockResolvedValue(doc([para("agent rewrote")], "h9"));
		vi.useFakeTimers({ shouldAdvanceTime: true });
		renderPane();
		await clickEdit();
		await clickSave();
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.toastAdd).toHaveBeenCalledTimes(1));
		expect(m.updateDocument).toHaveBeenCalledTimes(1);

		// The person chooses their version: it is saved on the fresh hash.
		m.updateDocument.mockResolvedValueOnce(doc([para("mine")], "h10"));
		const { actionProps } = m.toastAdd.mock.calls[0][0] as {
			actionProps: { onClick: () => void };
		};
		await act(async () => actionProps.onClick());
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(2));
		expect(m.updateDocument.mock.calls[1][1]).toBe("d");
		expect(m.updateDocument.mock.calls[1][2]).toEqual({
			content: [para("mine")],
		});
		expect(m.updateDocument.mock.calls[1][3]).toEqual({ ifMatch: "h9" });
	});

	it("never saves another document's text into this one after the person switches docs", async () => {
		const a = doc([para("a")], "h0");
		const b = { ...doc([para("b only")], "b0"), id: "b" };
		m.getDocument.mockImplementation(async (_p: string, id: string) =>
			id === "b" ? b : a,
		);
		m.editorBlocks.mockReturnValue([para("a"), para("mine")]);
		m.updateDocument.mockRejectedValueOnce({ response: { status: 412 } });
		const agent = doc([para("a"), para("agent")], "h9");
		m.getDocument.mockResolvedValueOnce(a).mockResolvedValueOnce(agent); // the reload after the 412
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const { switchTo } = renderPane("d");
		await clickEdit();
		await clickSave();
		// While the room gets its 1.5s to merge, the person opens doc B, whose
		// editor now holds text that happens to contain the agent's block.
		m.editorBlocks.mockReturnValue([para("a"), para("agent")]);
		switchTo("b");
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.toastAdd).toHaveBeenCalledTimes(1));
		// Only the first attempt reached the API: no retry carrying B's blocks.
		expect(m.updateDocument).toHaveBeenCalledTimes(1);

		// Keep my version, clicked after the switch: A gets A's text under If-Match.
		m.updateDocument.mockResolvedValueOnce(
			doc([para("a"), para("mine")], "h10"),
		);
		const { actionProps } = m.toastAdd.mock.calls[0][0] as {
			actionProps: { onClick: () => void };
		};
		await act(async () => actionProps.onClick());
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(2));
		expect(m.updateDocument.mock.calls[1].slice(1)).toEqual([
			"d",
			{ content: [para("a"), para("mine")] },
			{ ifMatch: "h9" },
		]);
	});

	async function conflict() {
		m.editorBlocks.mockReturnValue([para("mine")]);
		m.updateDocument.mockRejectedValueOnce({ response: { status: 412 } });
		m.getDocument
			.mockResolvedValueOnce(doc([para("a")], "h0"))
			.mockResolvedValue(doc([para("agent rewrote")], "h9"));
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const view = renderPane();
		await clickEdit();
		await clickSave();
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.toastAdd).toHaveBeenCalledTimes(1));
		await screen.findByText("Unsaved"); // the save has settled
		return view;
	}

	it("after a conflict the person is not told Saved, and the editor knows it is not stored", async () => {
		await conflict();
		expect(screen.queryByText(/^saved$/i)).toBeNull();
		expect(screen.getByText(/unsaved/i)).toBeTruthy();
		expect(m.saveFailed).toHaveBeenCalledTimes(1);
		// Nothing else is sent until the person edits or chooses.
		expect(m.updateDocument).toHaveBeenCalledTimes(1);
	});

	it("a later conflicting save replaces the warning instead of stacking another", async () => {
		await conflict();
		m.updateDocument.mockRejectedValueOnce({ response: { status: 412 } });
		vi.useFakeTimers({ shouldAdvanceTime: true });
		await clickSave();
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.toastAdd).toHaveBeenCalledTimes(2));
		expect(m.toastClose).toHaveBeenCalledWith("toast-1");
	});

	it("keeps working from the warning after the pane has unmounted", async () => {
		const { unmount } = await conflict();
		const { actionProps } = m.toastAdd.mock.calls[0][0] as {
			actionProps: { onClick: () => void };
		};
		unmount();
		m.updateDocument.mockResolvedValueOnce(doc([para("mine")], "h10"));
		await act(async () => actionProps.onClick());
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(2));
		expect(m.updateDocument.mock.calls[1].slice(1)).toEqual([
			"d",
			{ content: [para("mine")] },
			{ ifMatch: "h9" },
		]);
		await waitFor(() => expect(m.toastClose).toHaveBeenCalledWith("toast-1"));
	});

	// Conflict on doc d, then the person opens doc b (loaded as `b`).
	async function conflictOnDThenOpenB() {
		const a = doc([para("a")], "h0");
		const b = { ...doc([para("b")], "b0"), id: "b" };
		let dLoads = 0;
		let bLoads = 0;
		m.getDocument.mockImplementation(async (_p: string, id: string) =>
			id === "b"
				? ++bLoads === 1
					? b
					: { ...doc([para("b agent")], "b9"), id: "b" }
				: ++dLoads === 1
					? a
					: doc([para("agent rewrote")], "h9"),
		);
		m.editorBlocks.mockReturnValue([para("mine")]);
		m.updateDocument.mockRejectedValueOnce({ response: { status: 412 } });
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const view = renderPane("d");
		await clickEdit();
		await clickSave();
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.toastAdd).toHaveBeenCalledTimes(1));
		await screen.findByText("Unsaved"); // the save has settled
		m.editorBlocks.mockReturnValue([para("b typed")]);
		view.switchTo("b");
		await clickEdit();
		return view;
	}
	const onClickOf = (n: number) =>
		(m.toastAdd.mock.calls[n][0] as { actionProps: { onClick: () => void } })
			.actionProps.onClick;

	it("keeps doc d's warning open when doc b saves, and Keep my version still saves d", async () => {
		await conflictOnDThenOpenB();
		m.updateDocument.mockResolvedValueOnce({
			...doc([para("b typed")], "b1"),
			id: "b",
		});
		await clickSave();
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(2));
		expect(m.updateDocument.mock.calls[1][1]).toBe("b");
		await act(async () => {});
		expect(m.toastClose).not.toHaveBeenCalledWith("toast-1");

		m.updateDocument.mockResolvedValueOnce(doc([para("mine")], "h10"));
		await act(async () => onClickOf(0)());
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(3));
		expect(m.updateDocument.mock.calls[2].slice(1)).toEqual([
			"d",
			{ content: [para("mine")] },
			{ ifMatch: "h9" },
		]);
	});

	it("keeps doc d's warning open when doc b conflicts too, one warning per doc", async () => {
		await conflictOnDThenOpenB();
		m.updateDocument.mockRejectedValueOnce({ response: { status: 412 } });
		vi.useFakeTimers({ shouldAdvanceTime: true });
		await clickSave();
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.toastAdd).toHaveBeenCalledTimes(2));
		expect(m.toastClose).not.toHaveBeenCalledWith("toast-1");
	});

	it("shows Saved once Keep my version has saved the open doc", async () => {
		await conflict();
		m.updateDocument.mockResolvedValueOnce(doc([para("mine")], "h10"));
		await act(async () => onClickOf(0)());
		await waitFor(() => expect(screen.getByText(/^saved$/i)).toBeTruthy());
		expect(screen.queryByText(/unsaved/i)).toBeNull();
	});

	it("keeps text typed while Keep my version is saving unsaved, and saves it", async () => {
		await conflict();
		let finish: (d: unknown) => void = () => {};
		m.updateDocument.mockReturnValueOnce(
			new Promise((resolve) => {
				finish = resolve;
			}),
		);
		await act(async () => onClickOf(0)());
		await act(async () => screen.getByText("type-now").click());
		await act(async () => finish(doc([para("mine")], "h10")));
		await waitFor(() => expect(m.toastClose).toHaveBeenCalledWith("toast-1"));
		expect(await screen.findByText(/unsaved/i)).toBeTruthy();

		m.editorBlocks.mockReturnValue([para("mine"), para("more")]);
		m.updateDocument.mockResolvedValueOnce(
			doc([para("mine"), para("more")], "h11"),
		);
		await clickSave();
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(3));
		expect(m.updateDocument.mock.calls[2][3]).toEqual({ ifMatch: "h10" });
		await waitFor(() => expect(screen.getByText(/^saved$/i)).toBeTruthy());
	});

	it("another doc's Keep my version does not clear the open doc's unsaved state", async () => {
		await conflictOnDThenOpenB();
		await act(async () => screen.getByText("type-now").click());
		m.updateDocument.mockResolvedValueOnce(doc([para("mine")], "h10"));
		await act(async () => onClickOf(0)());
		await waitFor(() => expect(m.toastClose).toHaveBeenCalledWith("toast-1"));
		expect(await screen.findByText(/unsaved/i)).toBeTruthy();
	});

	it("shows Saved when a later save succeeds although an earlier one's conflict landed after it was queued", async () => {
		m.editorBlocks.mockReturnValue([para("mine")]);
		m.updateDocument
			.mockRejectedValueOnce({ response: { status: 412 } })
			.mockResolvedValueOnce(doc([para("mine")], "h10"));
		m.getDocument
			.mockResolvedValueOnce(doc([para("a")], "h0"))
			.mockResolvedValue(doc([para("agent rewrote")], "h9"));
		vi.useFakeTimers({ shouldAdvanceTime: true });
		renderPane();
		await clickEdit();
		// Both before the pane shows the first one as being saved.
		await act(async () => {
			fireEvent.keyDown(window, { key: "s", ctrlKey: true });
			fireEvent.keyDown(window, { key: "s", ctrlKey: true });
		});
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(2));
		await waitFor(() => expect(screen.getByText(/^saved$/i)).toBeTruthy());
		expect(screen.queryByText(/unsaved/i)).toBeNull();
	});

	it("a doc opened again after others recovers silently from its old base", async () => {
		const a = doc([para("a")], "h0");
		const b = { ...doc([para("b")], "b0"), id: "b" };
		let dLoads = 0;
		const agent = doc([para("a"), para("agent")], "h5");
		let refetched = () => {};
		const editing = new Promise<void>((resolve) => {
			refetched = resolve;
		});
		m.getDocument.mockImplementation(async (_p: string, id: string) => {
			if (id === "b") return b;
			if (++dLoads === 1) return a;
			// Not before Edit, so editing starts from the old text.
			await editing;
			return agent;
		});
		const { switchTo } = renderPane("d");
		await screen.findByTestId("editor");
		switchTo("b");
		await waitFor(() => expect(m.getDocument).toHaveBeenCalledWith("p", "b"));
		switchTo("d");
		await clickEdit();
		refetched();
		// The editor holds the agent's text plus the person's.
		const mine = [para("a"), para("agent"), para("mine")];
		m.editorBlocks.mockReturnValue(mine);
		m.updateDocument
			.mockRejectedValueOnce({ response: { status: 412 } })
			.mockResolvedValueOnce(doc(mine, "h6"));
		await clickSave();
		await waitFor(() =>
			expect(
				m.updateDocument.mock.calls.filter((c) => c[1] === "d"),
			).toHaveLength(2),
		);
		expect(m.toastAdd).not.toHaveBeenCalled();
		expect(m.updateDocument.mock.calls.at(-1)?.[3]).toEqual({ ifMatch: "h5" });
	});
});

describe("DocumentPane copy link", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		m.getDocument.mockResolvedValue(doc([para("a")], "h0"));
	});

	it("copies the document's own address and says so", async () => {
		m.copyToClipboard.mockResolvedValue(true);
		renderPane();
		await act(async () =>
			screen.getByRole("button", { name: /copy link/i }).click(),
		);
		expect(m.copyToClipboard).toHaveBeenCalledWith(
			`${window.location.origin}/projects/p/docs/d`,
		);
		expect(screen.getByRole("button", { name: /copied/i })).toBeTruthy();
	});

	it("does not claim the link was copied when copying failed", async () => {
		m.copyToClipboard.mockResolvedValue(false);
		renderPane();
		await act(async () =>
			screen.getByRole("button", { name: /copy link/i }).click(),
		);
		expect(screen.queryByRole("button", { name: /copied/i })).toBeNull();
	});
});

describe("DocumentPane editing", () => {
	const type = () => act(async () => screen.getByText("type-now").click());

	beforeEach(() => {
		vi.clearAllMocks();
		m.hasChanges.on = true;
		m.blocker.state = { status: "idle" };
		m.getDocument.mockResolvedValue(doc([para("a")], "h0"));
		m.editorBlocks.mockReturnValue([para("ab")]);
	});

	it("opens for reading, and saves nothing until Update is chosen", async () => {
		renderPane();
		await screen.findByRole("button", { name: "Edit" });
		expect(editable()).toBe("false");
		expect(screen.queryByRole("button", { name: "Update" })).toBeNull();

		await clickEdit();
		expect(editable()).toBe("true");
		await type();
		expect(screen.getByText("Unsaved")).toBeTruthy();
		expect(m.updateDocument).not.toHaveBeenCalled();

		m.updateDocument.mockResolvedValueOnce(doc([para("ab")], "h1"));
		// Saving refetches the document too.
		m.getDocument.mockResolvedValue(doc([para("ab")], "h1"));
		await clickButton("Update");
		await waitFor(() => expect(editable()).toBe("false"));
		expect(m.updateDocument).toHaveBeenCalledTimes(1);
		expect(screen.getByTestId("editor").textContent).toContain('"ab"');
		expect(screen.getByText("Saved")).toBeTruthy();
	});

	it("Mod+S saves and stays in the editor", async () => {
		m.updateDocument.mockResolvedValueOnce(doc([para("ab")], "h1"));
		renderPane();
		await clickEdit();
		await type();
		await clickSave();
		await waitFor(() => expect(screen.getByText("Saved")).toBeTruthy());
		expect(editable()).toBe("true");
	});

	it("Mod+S does nothing while reading", async () => {
		renderPane();
		await screen.findByRole("button", { name: "Edit" });
		await clickSave();
		expect(m.updateDocument).not.toHaveBeenCalled();
	});

	it("Update without changes goes back to reading and sends nothing", async () => {
		m.hasChanges.on = false;
		renderPane();
		await clickEdit();
		await clickButton("Update");
		expect(editable()).toBe("false");
		expect(m.updateDocument).not.toHaveBeenCalled();
	});

	it("keeps the text and the editor when Update fails, so it can be tried again", async () => {
		renderPane();
		await clickEdit();
		await type();
		m.updateDocument.mockRejectedValueOnce(new Error("network down"));
		await clickButton("Update");
		await waitFor(() => expect(m.saveFailed).toHaveBeenCalledTimes(1));
		expect(await screen.findByText("Unsaved")).toBeTruthy();
		expect(editable()).toBe("true");

		m.updateDocument.mockResolvedValueOnce(doc([para("ab")], "h1"));
		await clickButton("Update");
		await waitFor(() => expect(editable()).toBe("false"));
	});

	it("Close asks before it discards unsaved text", async () => {
		renderPane();
		await clickEdit();
		await type();
		await clickButton("Close");
		await screen.findByRole("alertdialog");
		await clickButton("Keep editing");
		expect(editable()).toBe("true");

		await clickButton("Close");
		await clickButton("Discard");
		expect(editable()).toBe("false");
		expect(m.updateDocument).not.toHaveBeenCalled();
	});

	it("Close does not ask when nothing was typed", async () => {
		renderPane();
		await clickEdit();
		await clickButton("Close");
		expect(screen.queryByRole("alertdialog")).toBeNull();
		expect(editable()).toBe("false");
	});

	it("holds back a navigation only while there is unsaved text", async () => {
		const view = renderPane();
		await clickEdit();
		expect(m.blocker.opts.disabled).toBe(true);
		await type();
		expect(m.blocker.opts.disabled).toBe(false);

		const proceed = vi.fn();
		m.blocker.state = { status: "blocked", proceed } as never;
		view.switchTo("d");
		await clickButton("Discard");
		expect(proceed).toHaveBeenCalledTimes(1);
		expect(m.updateDocument).not.toHaveBeenCalled();
	});

	it("a host that closes the pane is held back too", async () => {
		const leaveRef = createRef<LeaveDocument>();
		renderPane("d", { leaveRef });
		await clickEdit();
		const go = vi.fn();
		await act(async () => leaveRef.current?.(go));
		expect(go).toHaveBeenCalledTimes(1);

		await type();
		await act(async () => leaveRef.current?.(go));
		expect(go).toHaveBeenCalledTimes(1);
		await clickButton("Discard");
		expect(go).toHaveBeenCalledTimes(2);
	});

	it("opens an empty document for editing, once", async () => {
		m.getDocument.mockResolvedValue(doc(null as never, "h0"));
		renderPane();
		await screen.findByRole("button", { name: "Update" });
		await clickButton("Close");
		expect(editable()).toBe("false");
	});

	it("does not offer Lock while editing, as a lock drops the text", async () => {
		renderPane();
		await screen.findByRole("button", { name: "Lock" });
		await clickEdit();
		expect(screen.queryByRole("button", { name: "Lock" })).toBeNull();
	});

	it("keeps the editor when the document cannot be loaded again", async () => {
		const { qc } = renderPane();
		await clickEdit();
		await type();
		m.getDocument.mockRejectedValue(new Error("network down"));
		await act(async () => {
			await qc.invalidateQueries();
		});
		expect(editable()).toBe("true");
		expect(screen.getByText("Unsaved")).toBeTruthy();
	});
});
