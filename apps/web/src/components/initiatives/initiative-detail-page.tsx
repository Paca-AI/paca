import { useMutation, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
	ChartGantt,
	List,
	MoreVertical,
	Pencil,
	Plus,
	Trash2,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
	FieldRow,
	SectionHeading,
} from "@/components/projects/interactions/task-detail/primitives";
import { DateRangeEditor } from "@/components/projects/interactions/task-detail/property-field/date-editor";
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
	Breadcrumb,
	BreadcrumbItem,
	BreadcrumbList,
	BreadcrumbPage,
	BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Skeleton } from "@/components/ui/skeleton";
import { usePermissions } from "@/hooks/use-permissions";
import {
	ApiErrorCode,
	getApiErrorCode,
	isForbiddenError,
} from "@/lib/api-error";
import {
	deleteInitiative,
	type Initiative,
	type InitiativePayload,
	initiativeQueryOptions,
	updateInitiative,
} from "@/lib/initiative-api";
import { cn } from "@/lib/utils";
import { AddWorkDialog } from "./add-work-dialog";
import { Description } from "./description";
import { InitiativeFormDialog } from "./initiative-form-dialog";
import { PaceChart } from "./pace-chart";
import { ImportancePill, OwnerPill, StatusPill } from "./pills";
import { useInvalidateInitiatives } from "./use-invalidate-initiatives";
import { useLinkedWork } from "./use-linked-work";
import { ViewTabs } from "./view-tabs";
import { WorkList } from "./work-list";
import { WorkTimeline } from "./work-timeline";

export interface InitiativeDetailSearch {
	view?: "timeline";
}

export function parseInitiativeDetailSearch(
	search: Record<string, unknown>,
): InitiativeDetailSearch {
	return search.view === "timeline" ? { view: "timeline" } : {};
}

const TITLE_CLASSES =
	"w-full font-[Syne] text-xl font-bold leading-snug tracking-tight text-foreground lg:text-3xl";

export function InitiativeDetailPage({
	initiativeId,
	search,
}: {
	initiativeId: string;
	search: InitiativeDetailSearch;
}) {
	const { t } = useTranslation("initiatives");
	const { t: tProjects } = useTranslation("projects");
	const navigate = useNavigate();
	const { hasPermission } = usePermissions();
	// A hint: the API decides for this very initiative.
	const canWrite = hasPermission("initiatives:write");
	const [editing, setEditing] = useState(false);
	const [confirmingDelete, setConfirmingDelete] = useState(false);
	const invalidate = useInvalidateInitiatives();
	const query = useQuery(initiativeQueryOptions(initiativeId));

	const remove = useMutation({
		mutationFn: () => deleteInitiative(initiativeId),
		meta: { success: "deleted", subject: "initiative" },
		onSuccess: async () => {
			await navigate({ to: "/initiatives" });
			await invalidate();
		},
	});

	if (query.isPending) {
		return (
			<div className="mx-auto w-full max-w-5xl space-y-4 px-8 py-7">
				<Skeleton className="h-8 w-1/2" />
				<Skeleton className="h-56 w-full" />
			</div>
		);
	}
	const initiative = query.data;
	if (!initiative) {
		// Only these say the initiative is out of reach; anything else (the
		// network, a server error) says nothing about it and can be retried.
		const gone =
			getApiErrorCode(query.error) === ApiErrorCode.InitiativeNotFound ||
			isForbiddenError(query.error);
		return (
			<div className="p-8 text-sm text-muted-foreground">
				<p>{gone ? t("detail.notFound") : t("loadError")}</p>
				<div className="flex items-center gap-3">
					{!gone && (
						<button
							type="button"
							className="underline"
							onClick={() => query.refetch()}
						>
							{t("retry")}
						</button>
					)}
					<Link to="/initiatives" className="underline">
						{t("detail.back")}
					</Link>
				</div>
			</div>
		);
	}

	return (
		<div className="flex h-full flex-col overflow-hidden">
			<div className="flex shrink-0 items-center gap-3 border-b border-border/50 bg-muted/20 px-4 py-2.5">
				<Breadcrumb className="min-w-0">
					<BreadcrumbList className="flex-nowrap gap-1.5 text-sm">
						<BreadcrumbItem>
							<Link to="/initiatives" className="hover:text-foreground">
								{t("title")}
							</Link>
						</BreadcrumbItem>
						<BreadcrumbSeparator />
						<BreadcrumbItem className="min-w-0">
							<BreadcrumbPage className="max-w-56 truncate font-medium">
								{initiative.title}
							</BreadcrumbPage>
						</BreadcrumbItem>
					</BreadcrumbList>
				</Breadcrumb>
				<span className="hidden text-xs font-medium text-muted-foreground/90 md:inline">
					{tProjects("taskDetail.header.created", {
						date: new Date(initiative.created_at).toLocaleDateString(),
					})}
				</span>
				{canWrite && (
					<DropdownMenu>
						<DropdownMenuTrigger
							aria-label={t("detail.moreActions")}
							className="ml-auto flex size-7 items-center justify-center rounded-md text-muted-foreground/90 hover:bg-muted/60 hover:text-foreground"
						>
							<MoreVertical className="size-4" />
						</DropdownMenuTrigger>
						<DropdownMenuContent align="end" className="w-40">
							<DropdownMenuItem onClick={() => setEditing(true)}>
								<Pencil className="mr-2 size-3.5" />
								{t("actions.edit")}
							</DropdownMenuItem>
							<DropdownMenuItem
								className="text-destructive focus:text-destructive"
								onClick={() => setConfirmingDelete(true)}
							>
								<Trash2 className="mr-2 size-3.5" />
								{t("actions.delete")}
							</DropdownMenuItem>
						</DropdownMenuContent>
					</DropdownMenu>
				)}
			</div>

			<div className="relative flex-1 overflow-y-auto [scrollbar-gutter:stable]">
				<div className="mx-auto max-w-5xl space-y-6 px-4 py-5 pb-16 lg:space-y-8 lg:px-8 lg:py-7">
					<Title initiative={initiative} canWrite={canWrite} />

					<div>
						<SectionHeading>{t("detail.properties")}</SectionHeading>
						<Properties initiative={initiative} canWrite={canWrite} />
					</div>

					<div>
						<SectionHeading>{t("detail.progress")}</SectionHeading>
						<PaceChart
							initiative={initiative}
							canWrite={canWrite}
							onEditMetric={() => setEditing(true)}
						/>
					</div>

					<div>
						<SectionHeading>{t("fields.description")}</SectionHeading>
						<Description initiative={initiative} canWrite={canWrite} />
					</div>

					<div>
						<SectionHeading>{t("detail.linkedWork")}</SectionHeading>
						<Work
							initiative={initiative}
							canWrite={canWrite}
							view={search.view ?? "list"}
						/>
					</div>
				</div>
			</div>

			{editing && (
				<InitiativeFormDialog
					initiative={initiative}
					onClose={() => setEditing(false)}
				/>
			)}
			<AlertDialog open={confirmingDelete} onOpenChange={setConfirmingDelete}>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle>{t("delete.title")}</AlertDialogTitle>
						<AlertDialogDescription>
							{t("delete.description", { title: initiative.title })}
						</AlertDialogDescription>
					</AlertDialogHeader>
					<AlertDialogFooter>
						<AlertDialogCancel>{t("actions.cancel")}</AlertDialogCancel>
						<AlertDialogAction
							variant="destructive"
							disabled={remove.isPending}
							onClick={() => remove.mutate()}
						>
							{t("actions.delete")}
						</AlertDialogAction>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</div>
	);
}

/** One property saved on its own, as on a task. */
function useSaveInitiative(id: string) {
	const invalidate = useInvalidateInitiatives();
	return useMutation({
		mutationFn: (payload: InitiativePayload) => updateInitiative(id, payload),
		meta: { success: "updated", subject: "initiative" },
		onSuccess: invalidate,
	});
}

function Title({
	initiative,
	canWrite,
}: {
	initiative: Initiative;
	canWrite: boolean;
}) {
	const { t } = useTranslation("initiatives");
	const save = useSaveInitiative(initiative.id);
	// Null unless the title is being edited.
	const [draft, setDraft] = useState<string | null>(null);

	if (draft !== null) {
		const commit = () => {
			const title = draft.trim();
			setDraft(null);
			if (title && title !== initiative.title) save.mutate({ title });
		};
		return (
			<input
				// biome-ignore lint/a11y/noAutofocus: the reader just clicked the title
				autoFocus
				aria-label={t("fields.title")}
				maxLength={255}
				value={draft}
				onChange={(e) => setDraft(e.target.value)}
				onBlur={commit}
				onKeyDown={(e) => {
					if (e.key === "Enter") e.currentTarget.blur();
					if (e.key === "Escape") setDraft(null);
				}}
				className={cn(TITLE_CLASSES, "bg-transparent outline-none")}
			/>
		);
	}
	return (
		<h1 className={cn(TITLE_CLASSES, "break-words")}>
			{canWrite ? (
				<button
					type="button"
					onClick={() => setDraft(initiative.title)}
					className="-ml-2 cursor-text rounded-md px-2 py-1 text-left hover:bg-muted/40"
				>
					{initiative.title}
				</button>
			) : (
				initiative.title
			)}
		</h1>
	);
}

function Properties({
	initiative,
	canWrite,
}: {
	initiative: Initiative;
	canWrite: boolean;
}) {
	const { t } = useTranslation("initiatives");
	const { t: tProjects } = useTranslation("projects");
	const save = useSaveInitiative(initiative.id);
	const set = canWrite ? save.mutate : undefined;

	return (
		<div className="divide-y divide-border/50 overflow-hidden rounded-xl border border-border/50 bg-card/50">
			<FieldRow label={t("fields.status")}>
				<StatusPill
					value={initiative.status}
					onChange={set && ((status) => set({ status }))}
					disabled={save.isPending}
				/>
			</FieldRow>
			<FieldRow label={tProjects("taskDetail.properties.dates")}>
				<DateRangeEditor
					startDate={initiative.start_date}
					dueDate={initiative.target_date}
					canEdit={canWrite}
					onChange={(range) =>
						save.mutate({
							start_date: range.startDate?.slice(0, 10) ?? null,
							target_date: range.dueDate?.slice(0, 10) ?? null,
						})
					}
				/>
			</FieldRow>
			<FieldRow label={t("fields.owner")}>
				<OwnerPill
					value={initiative.owner_id ?? ""}
					owner={initiative.owner}
					onChange={set && ((id) => set({ owner_id: id || null }))}
					disabled={save.isPending}
				/>
			</FieldRow>
			<FieldRow label={tProjects("taskDetail.properties.importance")}>
				<ImportancePill
					value={initiative.importance}
					onChange={set && ((importance) => set({ importance }))}
					disabled={save.isPending}
				/>
			</FieldRow>
		</div>
	);
}

/** The linked work, as a list or on a timeline. */
function Work({
	initiative,
	canWrite,
	view,
}: {
	initiative: Initiative;
	canWrite: boolean;
	view: "list" | "timeline";
}) {
	const { t } = useTranslation("initiatives");
	const navigate = useNavigate();
	const { tasks, isPending, isError } = useLinkedWork(initiative.id);
	// The project the add dialog opens on; null while it is closed.
	const [adding, setAdding] = useState<string | null>(null);
	const { projects, partial } = initiative.work;
	const action =
		"flex items-center gap-1.5 rounded-md px-2 py-1 text-xs font-semibold text-muted-foreground hover:bg-muted/60 hover:text-foreground";

	return (
		<div className="overflow-hidden rounded-xl border border-border/50 bg-card/50">
			<div className="flex flex-wrap items-center gap-2 border-b border-border/50 bg-muted/20 px-3">
				<ViewTabs
					label={t("list.viewLabel")}
					value={view}
					options={[
						{
							value: "list",
							label: t("work.listView"),
							icon: <List className="size-3.5" />,
						},
						{
							value: "timeline",
							label: t("list.views.timeline"),
							icon: <ChartGantt className="size-3.5" />,
						},
					]}
					onChange={(next) =>
						void navigate({
							to: "/initiatives/$initiativeId",
							params: { initiativeId: initiative.id },
							search: next === "timeline" ? { view: next } : {},
							replace: true,
							resetScroll: false,
						})
					}
				/>
				{canWrite && (
					<div className="ml-auto flex items-center gap-1">
						<button
							type="button"
							className={action}
							onClick={() => setAdding("")}
						>
							<Plus className="size-3" />
							{t("work.add")}
						</button>
					</div>
				)}
			</div>
			{partial && (
				<p className="border-b border-border/50 bg-muted/40 px-4 py-1.5 text-xs text-muted-foreground">
					{t("work.partial")}
				</p>
			)}

			{view === "timeline" ? (
				<div className="h-[32rem]">
					<WorkTimeline initiative={initiative} />
				</div>
			) : isPending ? (
				<Skeleton className="m-4 h-24" />
			) : isError ? (
				<p className="p-4 text-sm text-destructive">{t("loadError")}</p>
			) : projects.length === 0 ? (
				<p className="py-10 text-center text-sm text-muted-foreground">
					{partial ? t("work.allHidden") : t("work.startHint")}
				</p>
			) : (
				<WorkList
					initiative={initiative}
					tasks={tasks}
					canWrite={canWrite}
					onAddWork={setAdding}
				/>
			)}

			{adding !== null && (
				<AddWorkDialog
					initiativeId={initiative.id}
					linkedIds={new Set(tasks.map((task) => task.id))}
					projects={projects}
					initialProjectId={adding}
					onClose={() => setAdding(null)}
				/>
			)}
		</div>
	);
}
