import { BlockNoteEditor } from "@blocknote/core";
import { blocksToYXmlFragment } from "@blocknote/core/yjs";
import { act, render, waitFor } from "@testing-library/react";
import { createRef, StrictMode } from "react";
import { describe, expect, it, vi } from "vitest";
import { customSchema } from "@/components/shared/blocknote-schema";
import {
	type CollabSession,
	CollabSession as Session,
} from "@/lib/collab-session";
import { DocEditor, type DocEditorHandle } from "./doc-editor";

vi.mock("@/lib/socket-client", () => ({ connectSocket: vi.fn() }));

const sock = {
	connected: true,
	on: () => sock,
	off: () => sock,
	emit: () => true,
	timeout: () => sock,
};

let session: CollabSession;
vi.mock("@/hooks/use-collab-session", () => ({
	useCollabSession: () => ({ phase: "ready", session, status: "ready" }),
}));
vi.mock("@/hooks/use-theme-mode", () => ({
	useThemeMode: () => ({ resolvedMode: "light" }),
}));

const blocks = [
	{
		type: "paragraph",
		props: {},
		content: [{ type: "text", text: "Stored content", styles: {} }],
		children: [],
	},
];

describe("DocEditor collaboration seeding", () => {
	it("writes the stored content into the shared doc under StrictMode", async () => {
		session = new Session(
			sock as never,
			{ projectId: "p", kind: "doc", id: "d" },
			{ name: "A", color: "#fff" },
		);
		session.seed = true;
		render(
			<StrictMode>
				<DocEditor content={blocks} editable projectId="p" docId="d" />
			</StrictMode>,
		);
		await waitFor(
			() => expect(session.fragment.toString()).toContain("Stored content"),
			{ timeout: 3000 },
		);
	});
});

describe("DocEditor save handle", () => {
	const mk = () =>
		new Session(
			sock as never,
			{ projectId: "p", kind: "doc", id: "d" },
			{ name: "A", color: "#fff" },
		);

	it("tells which saved hashes a peer in the room announced", async () => {
		session = mk();
		session.seed = true;
		const ref = createRef<DocEditorHandle>();
		render(
			<DocEditor ref={ref} content={blocks} editable projectId="p" docId="d" />,
		);
		await waitFor(() => expect(ref.current).not.toBeNull());
		await waitFor(() =>
			expect(session.awareness.getLocalState()).not.toBeNull(),
		);
		session.awareness.states.set(4242, { saved: "peer-hash" });
		ref.current?.announceSaved("my-hash");
		expect(ref.current?.isPeerSave("peer-hash")).toBe(true);
		// What this browser announced itself is not a peer's save.
		expect(ref.current?.isPeerSave("my-hash")).toBe(false);
		expect(session.awareness.getLocalState()?.saved).toBe("my-hash");
	});

	it("reports the editor's content in saved form", async () => {
		session = mk();
		session.seed = true;
		const ref = createRef<DocEditorHandle>();
		render(
			<DocEditor ref={ref} content={blocks} editable projectId="p" docId="d" />,
		);
		await waitFor(() =>
			expect(JSON.stringify(ref.current?.blocks())).toContain("Stored content"),
		);
		expect(JSON.stringify(ref.current?.blocks())).not.toContain('"id"');
	});

	it("has no peers when the editor is not collaborative", async () => {
		session = null as never;
		const ref = createRef<DocEditorHandle>();
		render(
			<DocEditor ref={ref} content={blocks} editable projectId="p" docId="d" />,
		);
		await waitFor(() => expect(ref.current).not.toBeNull());
		expect(ref.current?.isPeerSave("x")).toBe(false);
		expect(() => ref.current?.announceSaved("x")).not.toThrow();
	});
});

describe("DocEditor unsaved text", () => {
	const para = (text: string) => ({
		...blocks[0],
		content: [{ type: "text", text, styles: {} }],
	});
	const mk = (inRoom?: string) => {
		const s = new Session(
			sock as never,
			{ projectId: "p", kind: "doc", id: "d" },
			{ name: "A", color: "#fff" },
		);
		if (inRoom) {
			const editor = BlockNoteEditor.create({ schema: customSchema });
			blocksToYXmlFragment(editor, [para(inRoom)] as never, s.fragment);
		}
		return s;
	};
	async function open(content: unknown[]) {
		const ref = createRef<DocEditorHandle>();
		const onEdit = vi.fn();
		const onSave = vi.fn();
		const ui = (c: unknown[]) => (
			<DocEditor
				ref={ref}
				content={c}
				editable
				projectId="p"
				docId="d"
				onEdit={onEdit}
				onSave={onSave}
			/>
		);
		const view = render(ui(content));
		await waitFor(() => expect(ref.current).not.toBeNull());
		await act(async () => {});
		return {
			ref,
			onEdit,
			onSave,
			refetch: (c: unknown[]) => view.rerender(ui(c)),
		};
	}

	it("does not accept typing before the stored text is in the room", async () => {
		const typable = () =>
			document.querySelector(".bn-editor")?.getAttribute("contenteditable");
		session = mk();
		await open(blocks);
		expect(typable()).toBe("false");
		// The server picks this browser to write the stored text.
		act(() => (session as unknown as { grantSeed(): void }).grantSeed());
		await waitFor(() => expect(typable()).toBe("true"));
		expect(session.fragment.toString()).toContain("Stored content");
	});

	it("a stored document of blank lines only can be edited at once", async () => {
		session = mk();
		await open([{ type: "paragraph", props: {}, content: [], children: [] }]);
		expect(
			document.querySelector(".bn-editor")?.getAttribute("contenteditable"),
		).toBe("true");
	});

	it("a room that holds the stored text has nothing to save", async () => {
		session = mk("Stored content");
		const { ref, onEdit, onSave } = await open(blocks);
		expect(onEdit).not.toHaveBeenCalled();
		expect(ref.current?.save()).toBe(false);
		expect(onSave).not.toHaveBeenCalled();
	});

	it("text left in the room by a page reload is reported unsaved, and can be saved", async () => {
		session = mk("Typed before the reload");
		const { ref, onEdit, onSave } = await open(blocks);
		expect(onEdit).toHaveBeenCalledTimes(1);
		await waitFor(() =>
			expect(JSON.stringify(ref.current?.blocks())).toContain("Typed before"),
		);
		expect(ref.current?.save()).toBe(true);
		expect(JSON.stringify(onSave.mock.calls[0][0])).toContain("Typed before");
	});

	it("someone else's unsaved text in the room is not reported as this person's", async () => {
		session = mk("Being typed by a peer");
		session.awareness.states.set(4242, { user: { name: "B" } });
		const { ref, onEdit } = await open(blocks);
		expect(onEdit).not.toHaveBeenCalled();
		// Update still saves it, as it saves everyone's text.
		await waitFor(() =>
			expect(JSON.stringify(ref.current?.blocks())).toContain("by a peer"),
		);
		expect(ref.current?.save()).toBe(true);
	});

	it("without a live room, a refetch does not replace unsaved text", async () => {
		session = null as never;
		const { ref, refetch } = await open(blocks);
		await waitFor(() =>
			expect(JSON.stringify(ref.current?.blocks())).toContain("Stored content"),
		);
		// Nothing typed: the new version shows.
		refetch([para("Second version")]);
		await waitFor(() =>
			expect(JSON.stringify(ref.current?.blocks())).toContain("Second version"),
		);
		// Text the server refused is unsaved text.
		ref.current?.saveFailed();
		refetch([para("Third version")]);
		await act(async () => {});
		expect(JSON.stringify(ref.current?.blocks())).toContain("Second version");
		expect(ref.current?.save()).toBe(true);
	});
});
