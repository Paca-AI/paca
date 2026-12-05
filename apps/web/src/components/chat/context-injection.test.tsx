// Tests for the read-only context badges under a sent chat message
// (ContextItemReadOnlyRow): each badge links to the page of the item it
// names, and stays plain text when there is no page to link to.

import { render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ContextItem } from "@/lib/context-items";

const { mockUseParams } = vi.hoisted(() => ({ mockUseParams: vi.fn() }));

// <Link> needs a RouterProvider ancestor; render it as a plain anchor with
// the path params filled in, so a test can read where it points.
vi.mock("@tanstack/react-router", async () => {
	const actual = await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	);
	return {
		...actual,
		useParams: mockUseParams,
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
	};
});

import { ContextItemReadOnlyRow } from "./context-injection";

function item(overrides: Partial<ContextItem> & Pick<ContextItem, "type">) {
	return { id: `${overrides.type}-1`, title: overrides.type, ...overrides };
}

describe("ContextItemReadOnlyRow", () => {
	beforeEach(() => {
		mockUseParams.mockReturnValue({ projectId: "proj-1" });
	});

	it.each([
		["task", "/projects/proj-1/tasks/task-1"],
		["doc", "/projects/proj-1/docs/doc-1"],
		["conversation", "/projects/proj-1/conversations/conversation-1"],
		["automation", "/projects/proj-1/automation/automation-1"],
	] as const)("links a %s badge to its page", (type, href) => {
		render(<ContextItemReadOnlyRow items={[item({ type })]} />);
		expect(screen.getByRole("link", { name: type })).toHaveAttribute(
			"href",
			href,
		);
	});

	it("uses the item's own project over the one in the URL", () => {
		render(
			<ContextItemReadOnlyRow
				items={[item({ type: "doc", projectId: "proj-2" })]}
			/>,
		);
		expect(screen.getByRole("link", { name: "doc" })).toHaveAttribute(
			"href",
			"/projects/proj-2/docs/doc-1",
		);
	});

	it("leaves an annotation badge as text", () => {
		render(<ContextItemReadOnlyRow items={[item({ type: "annotation" })]} />);
		expect(screen.getByText("annotation")).toBeInTheDocument();
		expect(screen.queryByRole("link")).not.toBeInTheDocument();
	});

	describe("outside a project", () => {
		beforeEach(() => {
			mockUseParams.mockReturnValue({});
		});

		it("links a conversation badge to the global conversation page", () => {
			render(
				<ContextItemReadOnlyRow items={[item({ type: "conversation" })]} />,
			);
			expect(
				screen.getByRole("link", { name: "conversation" }),
			).toHaveAttribute("href", "/conversations/conversation-1");
		});

		it("leaves a task badge with no project as text", () => {
			render(<ContextItemReadOnlyRow items={[item({ type: "task" })]} />);
			expect(screen.getByText("task")).toBeInTheDocument();
			expect(screen.queryByRole("link")).not.toBeInTheDocument();
		});
	});

	it("renders nothing for a message with no context", () => {
		const { container } = render(<ContextItemReadOnlyRow items={[]} />);
		expect(container).toBeEmptyDOMElement();
	});
});
