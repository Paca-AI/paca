import { useCreateBlockNote } from "@blocknote/react";
import { BlockNoteView } from "@blocknote/shadcn";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useTaskReferenceMode } from "@/hooks/use-task-reference-mode";
import { apiClient } from "@/lib/api-client";
import { currentUserQueryOptions } from "@/lib/auth-api";
import { customSchema } from "./blocknote-schema";
import { TaskReferenceExtension } from "./blocknote-task-reference-decorations";
import { TaskReferenceView } from "./blocknote-task-references";
import { CommentDisplay, textToBlocks } from "./comment-blocknote";

const { navigate } = vi.hoisted(() => ({ navigate: vi.fn() }));
vi.mock("@tanstack/react-router", async (importOriginal) => ({
	...(await importOriginal<typeof import("@tanstack/react-router")>()),
	useNavigate: () => navigate,
}));

function renderAsReader(component: React.ReactNode, uid = "reader") {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	client.setQueryData(currentUserQueryOptions.queryKey, {
		id: uid,
		username: uid,
		full_name: "Reader",
		roles: [],
		must_change_password: false,
		created_at: "2026-01-01T00:00:00Z",
	});
	return render(
		<QueryClientProvider client={client}>{component}</QueryClientProvider>,
	);
}

function ModeControls() {
	const { setMode } = useTaskReferenceMode();
	return (
		<>
			<button type="button" onClick={() => setMode("link")}>
				Link mode
			</button>
			<button type="button" onClick={() => setMode("chip")}>
				Chip mode
			</button>
		</>
	);
}

afterEach(() => {
	vi.restoreAllMocks();
	navigate.mockClear();
});

describe("automatic task references", () => {
	it("keeps a key spanning different styles as plain text", () => {
		renderAsReader(
			<CommentDisplay
				blocks={[
					{
						type: "paragraph",
						content: [
							{ type: "text", text: "PACA", styles: { bold: true } },
							{ type: "text", text: "-42", styles: {} },
						],
					},
				]}
			/>,
		);
		expect(screen.queryByRole("link")).not.toBeInTheDocument();
		expect(screen.getByRole("paragraph")).toHaveTextContent("PACA-42");
	});

	it("verifies a cross-project link and only fetches its status when focused", async () => {
		const get = vi
			.spyOn(apiClient.instance, "get")
			.mockImplementation(async (path) => ({
				data: {
					data:
						path === "/tasks/by-key/PACA-42"
							? {
									id: "task-42",
									project_id: "target-project",
									title: "Fix signup form",
									status_id: "pending",
								}
							: { items: [{ id: "pending", name: "In progress" }] },
				},
			}));
		renderAsReader(
			<CommentDisplay blocks={textToBlocks("Depends on PACA-42.")} />,
		);
		const link = await screen.findByRole("link", { name: "PACA-42" });
		expect(link).toHaveAttribute("href", "/PACA-42");
		expect(get).toHaveBeenCalledExactlyOnceWith("/tasks/by-key/PACA-42");
		act(() => link.focus());
		expect(await screen.findByText("Fix signup form")).toBeInTheDocument();
		expect(await screen.findByText("In progress")).toBeInTheDocument();
		expect(get).toHaveBeenCalledWith("/projects/target-project/task-statuses");
		fireEvent.click(link);
		expect(navigate).toHaveBeenCalledWith({
			to: "/$taskKey",
			params: { taskKey: "PACA-42" },
		});
	});

	it("closes the preview when its link is removed from the page", async () => {
		vi.spyOn(apiClient.instance, "get").mockResolvedValue({
			data: {
				data: { id: "task-42", project_id: "p", title: "Fix signup form" },
			},
		});
		renderAsReader(<CommentDisplay blocks={textToBlocks("See PACA-42.")} />);
		const link = await screen.findByRole("link", { name: "PACA-42" });
		act(() => link.focus());
		expect(await screen.findByRole("tooltip")).toBeInTheDocument();
		// What a redraw by the editor does: no blur is delivered for it.
		vi.spyOn(link, "isConnected", "get").mockReturnValue(false);
		act(() => {
			link.parentElement?.append(document.createElement("span"));
		});
		await waitFor(() =>
			expect(screen.queryByRole("tooltip")).not.toBeInTheDocument(),
		);
	});

	it("keeps unverified keys and lookalike text as plain text", async () => {
		const get = vi
			.spyOn(apiClient.instance, "get")
			.mockRejectedValue(new Error("forbidden"));
		renderAsReader(
			<CommentDisplay
				blocks={textToBlocks("PRIVATE-12, COVID-19, UTF-8, Q1-2027.")}
			/>,
		);
		await waitFor(() => expect(get).toHaveBeenCalledTimes(4));
		expect(screen.queryByRole("link")).not.toBeInTheDocument();
		expect(screen.getByRole("paragraph")).toHaveTextContent(
			"PRIVATE-12, COVID-19, UTF-8, Q1-2027.",
		);
	});

	it("switches modes without rewriting editable or saved content, and ignores code and links", async () => {
		const get = vi
			.spyOn(apiClient.instance, "get")
			.mockImplementation(async (path) => ({
				data: {
					data: path.startsWith("/tasks/by-key/")
						? {
								id: "task-42",
								project_id: "target-project",
								title: "Fix signup form",
								status_id: "pending",
							}
						: { items: [{ id: "pending", name: "In progress" }] },
				},
			}));
		const editorRef = {
			read: () => "",
			replaceParagraph: (_text: string) => {},
		};
		function Editor() {
			const editor = useCreateBlockNote({
				schema: customSchema,
				extensions: [TaskReferenceExtension],
				initialContent: [
					{
						type: "paragraph",
						content: [
							"Depends on ",
							{ type: "text", text: "PACA-42", styles: { bold: true } },
							", see ",
							{ type: "link", href: "https://example.com", content: "PACA-60" },
							" and ",
							{ type: "text", text: "PACA-74", styles: { code: true } },
							" or https://example.com/PACA-88",
						],
					},
					{ type: "codeBlock", content: "PACA-81" },
				],
			});
			editorRef.read = () => JSON.stringify(editor.document);
			editorRef.replaceParagraph = (text) =>
				editor.updateBlock(editor.document[0], { content: text });
			return (
				<TaskReferenceView editor={editor} editable>
					<BlockNoteView editor={editor} />
				</TaskReferenceView>
			);
		}
		renderAsReader(
			<>
				<ModeControls />
				<Editor />
			</>,
		);
		const snapshot = editorRef.read();
		fireEvent.click(screen.getByRole("button", { name: "Link mode" }));
		const link = await screen.findByRole("link", { name: "PACA-42" });
		act(() => link.focus());
		expect(get).toHaveBeenCalledExactlyOnceWith("/tasks/by-key/PACA-42");
		expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
		const open = vi.spyOn(window, "open").mockImplementation(() => null);
		fireEvent.click(link);
		expect(navigate).not.toHaveBeenCalled();
		expect(open).not.toHaveBeenCalled();
		// Opens on mousedown: a browser may never send the click that follows.
		fireEvent.mouseDown(link, { ctrlKey: true });
		expect(open).toHaveBeenCalledExactlyOnceWith(
			"/PACA-42",
			"_blank",
			"noopener",
		);
		// The click that may follow must not open a second tab.
		fireEvent.click(link, { ctrlKey: true });
		expect(open).toHaveBeenCalledTimes(1);
		expect(screen.getByRole("link", { name: "PACA-60" })).toHaveAttribute(
			"href",
			"https://example.com",
		);
		expect(
			screen.queryByRole("link", { name: "PACA-74" }),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("link", { name: "PACA-81" }),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("link", { name: "PACA-88" }),
		).not.toBeInTheDocument();

		fireEvent.click(screen.getByRole("button", { name: "Chip mode" }));
		await waitFor(() =>
			expect(
				screen.getByRole("link", {
					name: "PACA-42 · Fix signup form · In progress",
				}),
			).toHaveAttribute(
				"data-task-reference-details",
				" · Fix signup form · In progress",
			),
		);
		expect(window.localStorage.getItem("paca:task-reference-mode:reader")).toBe(
			"chip",
		);
		expect(editorRef.read()).toBe(snapshot);
		fireEvent.click(screen.getByRole("button", { name: "Link mode" }));
		act(() => editorRef.replaceParagraph("See WEB-19."));
		expect(await screen.findByRole("link", { name: "WEB-19" })).toHaveAttribute(
			"data-task-reference",
			"WEB-19",
		);
		expect(
			screen.queryByRole("link", { name: /PACA-42/ }),
		).not.toBeInTheDocument();
	});
});
