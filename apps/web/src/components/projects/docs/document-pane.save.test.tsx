import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { forwardRef, useImperativeHandle } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const m = vi.hoisted(() => ({
	updateDocument: vi.fn(),
	getDocument: vi.fn(),
	toastAdd: vi.fn((_toast: unknown) => "toast-1"),
	toastClose: vi.fn(),
	editorBlocks: vi.fn(),
	isPeerSave: vi.fn(() => false),
	announceSaved: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({ useNavigate: () => vi.fn() }));
vi.mock("@/components/ui/toast", () => ({
	toast: { add: m.toastAdd, close: m.toastClose },
}));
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
		props: { onSave?: (b: unknown[] | null) => void },
		ref,
	) {
		useImperativeHandle(ref, () => ({
			save: () => {},
			blocks: m.editorBlocks,
			isPeerSave: m.isPeerSave,
			announceSaved: m.announceSaved,
		}));
		return (
			<button
				type="button"
				onClick={() => props.onSave?.(m.editorBlocks() as unknown[])}
			>
				save-now
			</button>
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

function renderPane() {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={qc}>
			<DocumentPane projectId="p" docId="d" />
		</QueryClientProvider>,
	);
}

async function clickSave() {
	await act(async () => screen.getByText("save-now").click());
}

describe("DocumentPane content save", () => {
	beforeEach(() => {
		vi.clearAllMocks();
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
});
