import { useInfiniteQuery } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { Spinner } from "@/components/ui/spinner";
import { showErrorToast } from "@/lib/notify";
import {
	projectMembersInfiniteQueryOptions,
	type TaskStatus,
} from "@/lib/project-api";
import { useTaskSelectionStore } from "@/lib/task-selection-store";
import { IMPORTANCE_BUCKET_VALUES, PRIORITY_LEVELS } from "./priority";
import type { TaskFieldUpdate } from "./view-utils";

const UNASSIGNED = "__unassigned";
/** Pages of the team loaded for "Assign to" before it stops (20 a page). */
const MAX_MEMBER_PAGES = 25;

/** A task a bulk change could not be applied to, and why. */
export interface BulkUpdateFailure {
	taskId: string;
	error: unknown;
}

/**
 * The bar that appears at the bottom of the table view while rows are
 * ticked. Picking a value applies it to every ticked task and waits for the
 * results: when all succeed the selection is cleared; when some are refused
 * (a task blocked by an open one, say) those stay ticked and a toast says how
 * many failed and why, so a partial failure never looks like success. Escape
 * clears the selection.
 */
export function BulkActionBar({
	projectId,
	statuses,
	onBulkUpdate,
}: {
	projectId: string;
	statuses: TaskStatus[];
	/** Applies `update` to each task and resolves with the ones that failed. */
	onBulkUpdate: (
		taskIds: string[],
		update: TaskFieldUpdate,
	) => Promise<BulkUpdateFailure[]>;
}) {
	const { t } = useTranslation("projects");
	const count = useTaskSelectionStore((s) => s.count);
	const clear = useTaskSelectionStore((s) => s.clear);
	const [busy, setBusy] = useState(false);

	// The whole project team, not just the people who already hold a task in
	// the loaded view. Agents are left out on purpose: assigning a task to one
	// starts it working, and a bulk change should not start a batch of agent
	// runs by accident. Loaded only once something is ticked.
	const team = useInfiniteQuery({
		...projectMembersInfiniteQueryOptions(projectId, { memberType: "human" }),
		enabled: count > 0,
	});
	const pagesLoaded = team.data?.pages.length ?? 0;
	useEffect(() => {
		if (
			team.hasNextPage &&
			!team.isFetchingNextPage &&
			!team.isFetchNextPageError &&
			pagesLoaded < MAX_MEMBER_PAGES
		) {
			void team.fetchNextPage();
		}
	}, [
		team.hasNextPage,
		team.isFetchingNextPage,
		team.isFetchNextPageError,
		team.fetchNextPage,
		pagesLoaded,
	]);
	const people = team.data?.pages.flatMap((page) => page.items) ?? [];
	// The list can fall short of the team: the first page failed, a later
	// one did, or the team is larger than the cap. Say so in the list rather
	// than let someone conclude a teammate is not in the project; opening the
	// list again retries a failed load.
	const firstPageFailed = team.isError;
	const nextPageFailed = team.isFetchNextPageError;
	const teamIncomplete =
		firstPageFailed ||
		nextPageFailed ||
		(team.hasNextPage && pagesLoaded >= MAX_MEMBER_PAGES);
	// Taken off the result first: checking its error flags narrows `team`
	// to a variant TypeScript then refuses to call these on.
	const { refetch: refetchTeam, fetchNextPage: fetchNextTeamPage } = team;
	const retryTeam = () => {
		if (firstPageFailed) void refetchTeam();
		else if (nextPageFailed) void fetchNextTeamPage();
	};

	useEffect(() => {
		if (count === 0) return;
		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape") clear();
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [count, clear]);

	if (count === 0) return null;

	const apply = async (update: TaskFieldUpdate) => {
		const taskIds = Object.keys(useTaskSelectionStore.getState().selected);
		setBusy(true);
		try {
			const failures = await onBulkUpdate(taskIds, update);
			if (failures.length === 0) {
				clear();
				return;
			}
			// Keep exactly the tasks that did not change ticked, so they can
			// be fixed and retried.
			useTaskSelectionStore
				.getState()
				.setSelected(failures.map((f) => f.taskId));
			showErrorToast({
				title: t("bulkEdit.partialFailure", {
					failed: failures.length,
					total: taskIds.length,
				}),
				error: failures[0].error,
			});
		} finally {
			setBusy(false);
		}
	};

	return (
		<div
			role="toolbar"
			aria-label={t("bulkEdit.toolbarLabel")}
			aria-busy={busy}
			className="fixed inset-x-4 bottom-20 z-50 mx-auto flex w-fit max-w-full flex-wrap items-center gap-2 rounded-xl border bg-popover px-3 py-2 text-popover-foreground shadow-lg"
		>
			<span className="flex items-center gap-1.5 px-1 text-sm font-medium tabular-nums">
				{busy ? <Spinner aria-hidden="true" className="size-3.5" /> : null}
				{t("bulkEdit.selected", { count })}
			</span>
			<NativeSelect
				size="sm"
				aria-label={t("bulkEdit.setStatus")}
				value=""
				disabled={busy}
				onChange={(e) => {
					if (e.target.value) void apply({ status_id: e.target.value });
				}}
			>
				<NativeSelectOption value="">
					{t("bulkEdit.setStatus")}
				</NativeSelectOption>
				{statuses.map((status) => (
					<NativeSelectOption key={status.id} value={status.id}>
						{status.name}
					</NativeSelectOption>
				))}
			</NativeSelect>
			<NativeSelect
				size="sm"
				aria-label={t("bulkEdit.setImportance")}
				value=""
				disabled={busy}
				onChange={(e) => {
					if (e.target.value !== "") {
						void apply({
							importance: IMPORTANCE_BUCKET_VALUES[Number(e.target.value)],
						});
					}
				}}
			>
				<NativeSelectOption value="">
					{t("bulkEdit.setImportance")}
				</NativeSelectOption>
				{PRIORITY_LEVELS.map((level) => (
					<NativeSelectOption key={level.value} value={String(level.value)}>
						{t(level.labelKey)}
					</NativeSelectOption>
				))}
			</NativeSelect>
			<NativeSelect
				size="sm"
				aria-label={t("bulkEdit.setAssignee")}
				value=""
				disabled={busy}
				onFocus={retryTeam}
				onChange={(e) => {
					if (e.target.value === UNASSIGNED) void apply({ assignee_ids: [] });
					else if (e.target.value) {
						void apply({ assignee_ids: [e.target.value] });
					}
				}}
			>
				<NativeSelectOption value="">
					{t("bulkEdit.setAssignee")}
				</NativeSelectOption>
				<NativeSelectOption value={UNASSIGNED}>
					{t("bulkEdit.unassigned")}
				</NativeSelectOption>
				{people.map((member) => (
					<NativeSelectOption key={member.id} value={member.id}>
						{member.full_name || member.username}
					</NativeSelectOption>
				))}
				{teamIncomplete ? (
					<NativeSelectOption value="" disabled>
						{t("bulkEdit.assigneeListIncomplete")}
					</NativeSelectOption>
				) : null}
			</NativeSelect>
			<label className="flex items-center gap-1.5 text-sm text-muted-foreground">
				{t("bulkEdit.dueDate")}
				<input
					type="date"
					disabled={busy}
					className="h-8 rounded-lg border border-input bg-transparent px-2 text-sm text-foreground disabled:opacity-50"
					onChange={(e) => {
						if (e.target.value) {
							void apply({ due_date: `${e.target.value}T00:00:00Z` });
						}
					}}
				/>
			</label>
			<Button
				variant="ghost"
				size="sm"
				disabled={busy}
				onClick={() => void apply({ due_date: null })}
			>
				{t("bulkEdit.clearDueDate")}
			</Button>
			<Button
				variant="ghost"
				size="icon-sm"
				aria-label={t("bulkEdit.clearSelection")}
				onClick={clear}
			>
				<X aria-hidden="true" />
			</Button>
		</div>
	);
}
