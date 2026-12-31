import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { forwardRef, useEffect, useImperativeHandle } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const m = vi.hoisted(() => ({
	updateDocument: vi.fn(),
	getDocument: vi.fn(),
	toastAdd: vi.fn((_toast: unknown) => `toast-${++m.toastSeq.n}`),
	toastSeq: { n: 0 },
	saveOnMount: { on: false },
	toastClose: vi.fn(),
	editorBlocks: vi.fn(),
	isPeerSave: vi.fn(() => false),
	announceSaved: vi.fn(),
	saveFailed: vi.fn(),
	copyToClipboard: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({ useNavigate: () => vi.fn() }));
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
		queryKey: ["projects", projectId, "docs", "detail", docId],
		queryFn: () => m.getDocument(projectId, docId),
	}),
	updateDocument: m.updateDocument,
}));
vi.mock("./doc-activity-pane", () => ({ DocActivityPane: () => null }));
vi.mock("./managed-copy-banner", () => ({ ManagedCopyBanner: () => null }));
vi.mock("./doc-editor", () => ({
	DocEditor: forwardRef(function FakeEditor(
		props: {
			onSave?: (b: unknown[] | null) => void;
			onDirtyChange?: (dirty: boolean) => void;
		},
		ref,
	) {
		// biome-ignore lint/correctness/useExhaustiveDependencies: fires once on mount
		useEffect(() => {
			// A save fired from the editor's mount effect, which runs before the
			// pane's own effects.
			if (m.saveOnMount.on) props.onSave?.(m.editorBlocks() as unknown[]);
		}, []);
		useImperativeHandle(ref, () => ({
			save: () => {},
			blocks: m.editorBlocks,
			isPeerSave: m.isPeerSave,
			announceSaved: m.announceSaved,
			saveFailed: m.saveFailed,
		}));
		return (
			<>
				<button
					type="button"
					onClick={() => props.onSave?.(m.editorBlocks() as unknown[])}
				>
					save-now
				</button>
				<button type="button" onClick={() => props.onDirtyChange?.(true)}>
					type-now
				</button>
			</>
		);
	}),
}));

import { DocumentPane } from "./document-pane";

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

function renderPane(docId = "d") {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	const ui = (id: string) => (
		<QueryClientProvider client={qc}>
			<DocumentPane projectId="p" docId={id} />
		</QueryClientProvider>
	);
	const view = render(ui(docId));
	return { ...view, switchTo: (id: string) => view.rerender(ui(id)) };
}

async function clickSave() {
	await act(async () => screen.getByText("save-now").click());
}

describe("DocumentPane content save", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		m.toastSeq.n = 0;
		m.saveOnMount.on = false;
		m.getDocument.mockResolvedValue(doc([para("a")], "h0"));
	});

	it("sends the loaded content hash, then the one the save returned", async () => {
		m.editorBlocks.mockReturnValue([para("ab")]);
		m.updateDocument
			.mockResolvedValueOnce(doc([para("ab")], "h1"))
			.mockResolvedValueOnce(doc([para("ab")], "h2"));
		renderPane();
		await screen.findByText("save-now");
		await clickSave();
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(1));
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
		await screen.findByText("save-now");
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
		await screen.findByText("save-now");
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
		await screen.findByText("save-now");
		await clickSave();
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.toastAdd).toHaveBeenCalledTimes(1));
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
		await screen.findByText("save-now");
		await clickSave();
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.toastAdd).toHaveBeenCalledTimes(1));
		m.editorBlocks.mockReturnValue([para("b typed")]);
		view.switchTo("b");
		await screen.findByText("save-now");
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
		expect(screen.getByText(/unsaved/i)).toBeTruthy();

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
		expect(screen.getByText(/unsaved/i)).toBeTruthy();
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
		await screen.findByText("save-now");
		await clickSave();
		await clickSave();
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		vi.useRealTimers();
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(2));
		await waitFor(() => expect(screen.getByText(/^saved$/i)).toBeTruthy());
		expect(screen.queryByText(/unsaved/i)).toBeNull();
	});

	it("does not drop a save made before the pane's own effects ran", async () => {
		m.saveOnMount.on = true;
		m.editorBlocks.mockReturnValue([para("ab")]);
		m.updateDocument.mockResolvedValueOnce(doc([para("ab")], "h1"));
		renderPane();
		await waitFor(() => expect(m.updateDocument).toHaveBeenCalledTimes(1));
		expect(m.updateDocument.mock.calls[0][3]).toEqual({ ifMatch: "h0" });
	});

	it("a doc opened again after others recovers silently from its old base", async () => {
		const a = doc([para("a")], "h0");
		const b = { ...doc([para("b")], "b0"), id: "b" };
		let dLoads = 0;
		const agent = doc([para("a"), para("agent")], "h5");
		m.getDocument.mockImplementation(async (_p: string, id: string) =>
			id === "b" ? b : ++dLoads === 1 ? a : agent,
		);
		const { switchTo } = renderPane("d");
		await screen.findByText("save-now");
		switchTo("b");
		await waitFor(() => expect(m.getDocument).toHaveBeenCalledWith("p", "b"));
		switchTo("d");
		await screen.findByText("save-now");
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
