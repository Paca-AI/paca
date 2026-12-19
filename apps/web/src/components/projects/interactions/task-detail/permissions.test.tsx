import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Task } from "@/lib/interaction-api";

const seen = vi.hoisted(() => ({
	header: vi.fn((_props: Record<string, unknown>) => null),
	activity: vi.fn((_props: Record<string, unknown>) => null),
}));
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => vi.fn() }));
vi.mock("./task-header", () => ({ TaskHeader: seen.header }));
vi.mock("./activity-pane", () => ({ TaskActivityPane: seen.activity }));
vi.mock("./attachments-section", () => ({ AttachmentsSection: () => null }));
vi.mock("./description-section", () => ({ DescriptionSection: () => null }));
vi.mock("./properties-panel", () => ({ PropertiesPanel: () => null }));
vi.mock("./subtasks-section", () => ({ SubtasksSection: () => null }));
vi.mock("./task-git-section", () => ({ TaskGitSection: () => null }));
vi.mock("./task-links-section", () => ({ TaskLinksSection: () => null }));

import { TaskDetailModal } from ".";

const task = {
	id: "t1",
	project_id: "p1",
	task_number: 1,
	title: "Broken login",
} as Task;

describe("TaskDetailModal permissions", () => {
	afterEach(cleanup);

	it.each([
		{ canEdit: true, canDelete: false, canComment: false },
		{ canEdit: false, canDelete: true, canComment: false },
		{ canEdit: false, canDelete: false, canComment: true },
	])("passes each permission to its own controls: %o", (permissions) => {
		render(
			<QueryClientProvider
				client={
					new QueryClient({
						defaultOptions: { queries: { retry: false, enabled: false } },
					})
				}
			>
				<TaskDetailModal
					task={task}
					open
					onOpenChange={vi.fn()}
					statuses={[]}
					taskTypes={[]}
					projectId="p1"
					{...permissions}
				/>
			</QueryClientProvider>,
		);
		expect(seen.header.mock.lastCall?.[0].canDelete).toBe(
			permissions.canDelete,
		);
		expect(seen.activity.mock.lastCall?.[0]).toMatchObject({
			canEdit: permissions.canEdit,
			canComment: permissions.canComment,
		});
	});
});
