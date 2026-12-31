import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const pane = vi.hoisted(() => vi.fn((_props: Record<string, unknown>) => null));
vi.mock("@/components/shared/activity-pane", () => ({ ActivityPane: pane }));

import { TaskActivityPane } from "./activity-pane";

/** The props the shared pane gets: an absent callback hides its control. */
function paneProps(props: { canEdit: boolean; canComment: boolean }) {
	render(
		<QueryClientProvider
			client={
				new QueryClient({
					defaultOptions: { queries: { retry: false, enabled: false } },
				})
			}
		>
			<TaskActivityPane projectId="p1" taskId="t1" {...props} />
		</QueryClientProvider>,
	);
	return pane.mock.lastCall?.[0] ?? {};
}

describe("TaskActivityPane", () => {
	afterEach(() => {
		cleanup();
		pane.mockClear();
	});

	it("lets someone who may only comment write, edit and delete comments", () => {
		const props = paneProps({ canEdit: false, canComment: true });
		expect(props.addComment).toBeTypeOf("function");
		expect(props.updateComment).toBeTypeOf("function");
		expect(props.deleteComment).toBeTypeOf("function");
		// Reverting a change and uploading a file both write to the task.
		expect(props.onRevert).toBeUndefined();
		expect(props.attachmentTaskId).toBeUndefined();
	});

	it("offers no comment controls to someone who may only edit the task", () => {
		const props = paneProps({ canEdit: true, canComment: false });
		expect(props.addComment).toBeUndefined();
		expect(props.updateComment).toBeUndefined();
		expect(props.deleteComment).toBeUndefined();
		expect(props.onRevert).toBeTypeOf("function");
		expect(props.attachmentTaskId).toBe("t1");
	});

	it("does not offer to go back to a sprint that was deleted", () => {
		const isRevertable = paneProps({ canEdit: true, canComment: false })
			.isRevertable as (entry: unknown) => boolean;
		const entry = (change: object) => ({
			activity_type: "task.updated",
			content: {
				changes: [{ field: "sprint", old: "s1", new: "", ...change }],
			},
		});
		expect(isRevertable(entry({}))).toBe(true);
		expect(isRevertable(entry({ old_name: "Sprint 7" }))).toBe(false);
	});
});
