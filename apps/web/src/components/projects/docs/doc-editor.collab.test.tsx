import { render, waitFor } from "@testing-library/react";
import { createRef } from "react";
import { StrictMode } from "react";
import { describe, expect, it, vi } from "vitest";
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
