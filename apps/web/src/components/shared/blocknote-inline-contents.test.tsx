import type { PartialBlock } from "@blocknote/core";
import { useCreateBlockNote } from "@blocknote/react";
import { BlockNoteView } from "@blocknote/shadcn";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ComponentProps, ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { apiClient } from "@/lib/api-client";
import { customSchema } from "./blocknote-schema";
import { CommentDisplay } from "./comment-blocknote";

const { mockUseParams, mockUseRouter } = vi.hoisted(() => ({
	mockUseParams: vi.fn(() => ({ projectId: "proj-1" })),
	mockUseRouter: vi.fn(() => ({})),
}));

vi.mock("@tanstack/react-router", async (importOriginal) => ({
	...(await importOriginal<typeof import("@tanstack/react-router")>()),
	useParams: mockUseParams,
	useRouter: mockUseRouter,
	Link: ({
		children,
		to,
		params,
		...rest
	}: ComponentProps<"a"> & {
		to: string;
		params?: Record<string, string>;
	}) => (
		<a
			href={to.replace(/\$(\w+)/g, (_, name) => params?.[name] ?? "")}
			{...rest}
		>
			{children}
		</a>
	),
}));

function renderWithQueryClient(ui: ReactNode) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={client}>{ui}</QueryClientProvider>,
	);
}

function EditableMentionEditor({
	blocks,
}: {
	blocks: PartialBlock<
		typeof customSchema.blockSchema,
		typeof customSchema.inlineContentSchema,
		typeof customSchema.styleSchema
	>[];
}) {
	const editor = useCreateBlockNote({
		schema: customSchema,
		initialContent: blocks,
	});
	return <BlockNoteView editor={editor} editable />;
}

afterEach(() => {
	vi.restoreAllMocks();
	mockUseParams.mockReturnValue({ projectId: "proj-1" });
	mockUseRouter.mockReturnValue({});
});

describe("BlockNote task and doc mentions", () => {
	it("renders taskReference and docReference as links in read-only views", async () => {
		vi.spyOn(apiClient.instance, "get").mockImplementation(async (path) => {
			if (path === "/projects/proj-1/tasks/task-42") {
				return { data: { data: { id: "task-42", title: "Fix login" } } };
			}
			if (path === "/projects/proj-1/docs/doc-7") {
				return { data: { data: { id: "doc-7", title: "Architecture" } } };
			}
			throw new Error(`Unexpected GET ${path}`);
		});

		renderWithQueryClient(
			<CommentDisplay
				blocks={[
					{
						type: "paragraph",
						content: [
							{
								type: "taskReference",
								props: { id: "task-42", title: "Fix login", status: "open" },
							},
							" and ",
							{
								type: "docReference",
								props: { id: "doc-7", title: "Architecture" },
							},
						],
					},
				]}
			/>,
		);

		const taskLink = await screen.findByRole("link", { name: "Fix login" });
		expect(taskLink).toHaveAttribute("href", "/projects/proj-1/tasks/task-42");

		const docLink = await screen.findByRole("link", { name: "Architecture" });
		expect(docLink).toHaveAttribute("href", "/projects/proj-1/docs/doc-7");

		const clickEvent = new MouseEvent("click", {
			bubbles: true,
			cancelable: true,
		});
		taskLink.dispatchEvent(clickEvent);
		expect(clickEvent.defaultPrevented).toBe(false);
	});

	it("prevents navigation on plain click in editable mode, but opens new tab on Ctrl/Cmd-click", async () => {
		vi.spyOn(apiClient.instance, "get").mockResolvedValue({
			data: { data: { id: "task-99", title: "Editable task" } },
		});
		const openSpy = vi.spyOn(window, "open").mockImplementation(() => null);

		renderWithQueryClient(
			<EditableMentionEditor
				blocks={[
					{
						type: "paragraph",
						content: [
							{
								type: "taskReference",
								props: {
									id: "task-99",
									title: "Editable task",
									status: "open",
								},
							},
						],
					},
				]}
			/>,
		);

		const taskLink = await screen.findByRole("link", { name: "Editable task" });

		const plainClick = new MouseEvent("click", {
			bubbles: true,
			cancelable: true,
		});
		taskLink.dispatchEvent(plainClick);
		expect(plainClick.defaultPrevented).toBe(true);
		expect(openSpy).not.toHaveBeenCalled();

		fireEvent.click(taskLink, { ctrlKey: true });
		expect(openSpy).toHaveBeenCalledWith(
			expect.stringContaining("/projects/proj-1/tasks/task-99"),
			"_blank",
			"noopener",
		);
	});

	it("renders stored title as plain text when item is deleted or inaccessible", async () => {
		vi.spyOn(apiClient.instance, "get").mockRejectedValue(
			new Error("Not found"),
		);

		renderWithQueryClient(
			<CommentDisplay
				blocks={[
					{
						type: "paragraph",
						content: [
							{
								type: "taskReference",
								props: {
									id: "deleted-task",
									title: "Deleted task",
									status: "open",
								},
							},
							{
								type: "docReference",
								props: { id: "hidden-doc", title: "Private doc" },
							},
						],
					},
				]}
			/>,
		);

		expect(await screen.findByText("Deleted task")).toBeInTheDocument();
		expect(screen.getByText("Private doc")).toBeInTheDocument();
		await waitFor(() => {
			expect(screen.queryByRole("link")).not.toBeInTheDocument();
		});
	});
});
