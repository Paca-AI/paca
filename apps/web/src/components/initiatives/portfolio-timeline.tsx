import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import type { DateUpdate } from "@/components/projects/interactions/gantt-scale";
import { GanttView } from "@/components/projects/interactions/gantt-view";
import {
	INITIATIVE_STATUSES,
	type Initiative,
	type InitiativeStatus,
	updateInitiative,
} from "@/lib/initiative-api";
import type { Task } from "@/lib/interaction-api";
import { notifyError } from "@/lib/notify";
import type { TaskStatus } from "@/lib/project-api";
import { isOverdue, STATUS_COLORS, STATUS_LABEL_KEYS } from "./initiative-meta";
import { useInvalidateInitiatives } from "./use-invalidate-initiatives";
import { useRememberedZoom } from "./use-remembered-zoom";

/** One initiative as a timeline row: the Gantt view speaks tasks. */
function toRow(initiative: Initiative): Task {
	return {
		id: initiative.id,
		project_id: "",
		title: initiative.title,
		task_number: 0,
		status_id: initiative.status,
		importance: initiative.importance,
		custom_fields: {},
		start_date: initiative.start_date,
		due_date: initiative.target_date,
		created_at: initiative.created_at,
		updated_at: initiative.updated_at,
		assignment_mode: "manual",
	};
}

/** The dates a drag changed, in the initiative's names. */
function toDates(update: DateUpdate) {
	return {
		...("start_date" in update ? { start_date: update.start_date } : {}),
		...("due_date" in update ? { target_date: update.due_date } : {}),
	};
}

/** Every initiative on one timeline, grouped by status. Dragging a bar moves
 *  its dates; dragging a row to another group changes its status. */
export function PortfolioTimeline({
	initiatives,
	canEdit,
	onOpen,
	pagination,
}: {
	initiatives: Initiative[];
	canEdit: boolean;
	onOpen: (id: string) => void;
	pagination?: React.ComponentProps<typeof GanttView>["pagination"];
}) {
	const { t } = useTranslation("initiatives");
	const invalidate = useInvalidateInitiatives();
	const [zoom, setZoom] = useRememberedZoom("initiatives", "month");
	// A status change shows at once; the refetch confirms or undoes it.
	const [moved, setMoved] = useState<Record<string, InitiativeStatus>>({});

	const tasks = useMemo(
		() =>
			initiatives.map((i) => {
				const row = toRow(i);
				return moved[i.id] ? { ...row, status_id: moved[i.id] } : row;
			}),
		[initiatives, moved],
	);
	const byId = useMemo(
		() => new Map(initiatives.map((i) => [i.id, i])),
		[initiatives],
	);
	const statuses = useMemo<TaskStatus[]>(
		() =>
			INITIATIVE_STATUSES.map((status, position) => ({
				id: status,
				project_id: "",
				name: t(STATUS_LABEL_KEYS[status]),
				color: STATUS_COLORS[status],
				position,
				category: status === "completed" ? "done" : "todo",
				created_at: "",
				updated_at: "",
			})),
		[t],
	);

	const reschedule = async (id: string, update: DateUpdate) => {
		await updateInitiative(id, toDates(update));
		await invalidate();
	};

	const move = async (id: string, status: InitiativeStatus) => {
		setMoved((prev) => ({ ...prev, [id]: status }));
		try {
			await updateInitiative(id, { status });
			await invalidate();
		} catch (err) {
			notifyError(err);
		} finally {
			setMoved(({ [id]: _done, ...rest }) => rest);
		}
	};

	return (
		<GanttView
			viewKey="initiatives"
			tasks={tasks}
			statuses={statuses}
			taskTypes={[]}
			columnBy="status"
			viewConfig={{ fields: ["title"], subtask_mode: "hidden" }}
			canEdit={canEdit}
			onMoveToColumn={
				canEdit
					? (id, update) => {
							const status = update.status_id as InitiativeStatus | undefined;
							if (status) void move(id, status);
						}
					: undefined
			}
			onRescheduleTask={canEdit ? reschedule : undefined}
			zoom={zoom}
			onZoomChange={setZoom}
			onTaskClick={(task) => onOpen(task.id)}
			isOverdue={(task) => {
				const initiative = byId.get(task.id);
				return !!initiative && isOverdue(initiative);
			}}
			hideContextMenu
			columnLabel={t("timeline.initiativeColumn")}
			emptyLabel={t("list.empty")}
			pagination={pagination}
		/>
	);
}
