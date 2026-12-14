// The create and edit dialog. It reads like the page it makes: a title written
// in place, the properties as pills, then the measure of success.

import { useMutation } from "@tanstack/react-query";
import { ArrowRight, Target } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { DateRangeEditor } from "@/components/projects/interactions/task-detail/property-field/date-editor";
import {
	CommentEditor,
	type CommentEditorHandle,
} from "@/components/shared/comment-blocknote";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	createInitiative,
	type Initiative,
	type InitiativePayload,
	type InitiativeStatus,
	updateInitiative,
} from "@/lib/initiative-api";
import { cn } from "@/lib/utils";
import { elapsedShare, percent } from "./initiative-meta";
import { ImportancePill, OwnerPill, StatusPill } from "./pills";
import { ProgressBar } from "./progress-bar";
import { useInvalidateInitiatives } from "./use-invalidate-initiatives";

interface FormState {
	title: string;
	status: InitiativeStatus;
	importance: number;
	ownerId: string;
	startDate: string;
	targetDate: string;
	metricName: string;
	metricUnit: string;
	baseline: string;
	target: string;
	current: string;
}

const num = (v: number | null | undefined) => (v == null ? "" : String(v));
const parseNum = (v: string) => (v.trim() === "" ? null : Number(v));

function initialState(
	initiative: Initiative | undefined,
	status: InitiativeStatus,
): FormState {
	return {
		title: initiative?.title ?? "",
		status: initiative?.status ?? status,
		importance: initiative?.importance ?? 0,
		ownerId: initiative?.owner_id ?? "",
		startDate: initiative?.start_date ?? "",
		targetDate: initiative?.target_date ?? "",
		metricName: initiative?.metric.name ?? "",
		metricUnit: initiative?.metric.unit ?? "",
		baseline: num(initiative?.metric.baseline),
		target: num(initiative?.metric.target),
		current: num(initiative?.metric.current),
	};
}

/** The request for a form. Editing sends the current value only when it was
 *  changed, because sending it records when the metric was last updated. */
function toPayload(
	form: FormState,
	initiative?: Initiative,
): InitiativePayload {
	const current = parseNum(form.current);
	const currentChanged = current !== (initiative?.metric.current ?? null);
	return {
		title: form.title.trim(),
		status: form.status,
		importance: form.importance,
		owner_id: form.ownerId || null,
		start_date: form.startDate || null,
		target_date: form.targetDate || null,
		metric: {
			name: form.metricName.trim() || null,
			unit: form.metricUnit.trim() || null,
			baseline: parseNum(form.baseline),
			target: parseNum(form.target),
			...(currentChanged ? { current } : {}),
		},
	};
}

const FIELD =
	"w-full min-w-0 rounded-lg border border-border/50 bg-muted/15 px-3 py-2 text-sm font-medium outline-none placeholder:text-muted-foreground/90 focus:border-primary/40 focus:ring-2 focus:ring-primary/15";

/** Creates an initiative, or edits `initiative` when given. Mounted only
 *  while open, so every opening starts from the stored values. */
export function InitiativeFormDialog({
	initiative,
	defaultStatus = "proposed",
	onClose,
	onSaved,
}: {
	initiative?: Initiative;
	defaultStatus?: InitiativeStatus;
	onClose: () => void;
	onSaved?: (saved: Initiative) => void;
}) {
	const { t } = useTranslation("initiatives");
	const { t: tProjects } = useTranslation("projects");
	const [form, setForm] = useState(() =>
		initialState(initiative, defaultStatus),
	);
	// The description is written here only when creating; afterwards it is
	// edited on the page, so saving this dialog can never overwrite it.
	const editor = useRef<CommentEditorHandle>(null);
	const invalidate = useInvalidateInitiatives();
	const set = <K extends keyof FormState>(key: K, value: FormState[K]) =>
		setForm((prev) => ({ ...prev, [key]: value }));

	const save = useMutation({
		mutationFn: () => {
			const payload = toPayload(form, initiative);
			if (initiative) return updateInitiative(initiative.id, payload);
			const blocks = editor.current?.getBlocks() ?? [];
			return createInitiative(
				blocks.length > 0 ? { ...payload, description: blocks } : payload,
			);
		},
		meta: {
			success: initiative ? "updated" : "created",
			subject: "initiative",
		},
		onSuccess: async (saved) => {
			await invalidate();
			onSaved?.(saved);
			onClose();
		},
	});

	const submit = (e: FormEvent) => {
		e.preventDefault();
		if (form.title.trim()) save.mutate();
	};

	// What the progress card will show for these numbers.
	const [baseline, target, current] = [
		parseNum(form.baseline),
		parseNum(form.target),
		parseNum(form.current),
	];
	const progress =
		baseline === null ||
		target === null ||
		current === null ||
		baseline === target
			? null
			: (current - baseline) / (target - baseline);
	const today = elapsedShare({
		status: form.status,
		start_date: form.startDate || null,
		target_date: form.targetDate || null,
	});

	const number = (key: "baseline" | "current" | "target") => (
		<label className="flex min-w-0 flex-1 flex-col gap-1">
			<span className="text-xs font-medium text-muted-foreground">
				{t(`metric.${key}`)}
			</span>
			<input
				type="number"
				step="any"
				value={form[key]}
				onChange={(e) => set(key, e.target.value)}
				className={cn(FIELD, "tabular-nums")}
			/>
		</label>
	);
	const arrow = (
		<ArrowRight
			aria-hidden
			className="mb-2.5 size-3.5 shrink-0 text-muted-foreground/70"
		/>
	);

	return (
		<Dialog open onOpenChange={(open) => !open && onClose()}>
			<DialogContent className="flex max-h-[90vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
				<DialogHeader className="border-b border-border/50 bg-muted/20 px-5 py-3">
					<DialogTitle className="flex items-center gap-2 text-sm font-semibold text-muted-foreground">
						<Target aria-hidden className="size-3.5" />
						{initiative ? t("form.editTitle") : t("form.createTitle")}
					</DialogTitle>
				</DialogHeader>
				<form onSubmit={submit} className="flex min-h-0 flex-col">
					<div className="min-h-0 space-y-4 overflow-y-auto px-5 py-4">
						<input
							autoFocus
							required
							maxLength={255}
							aria-label={t("fields.title")}
							placeholder={t("form.titlePlaceholder")}
							value={form.title}
							onChange={(e) => set("title", e.target.value)}
							className="w-full bg-transparent font-[Syne] text-2xl font-bold tracking-tight outline-none placeholder:text-muted-foreground/60"
						/>
						{!initiative && (
							<div className="-mx-3 min-h-16 [&_.bn-editor]:min-h-16">
								<CommentEditor ref={editor} />
							</div>
						)}
						<div className="flex flex-wrap items-center gap-2">
							<StatusPill
								value={form.status}
								onChange={(v) => set("status", v)}
							/>
							<ImportancePill
								emptyLabel={tProjects("taskDetail.properties.importance")}
								value={form.importance}
								onChange={(v) => set("importance", v)}
							/>
							<OwnerPill
								value={form.ownerId}
								owner={initiative?.owner}
								onChange={(v) => set("ownerId", v)}
							/>
							<DateRangeEditor
								canEdit
								startDate={form.startDate || null}
								dueDate={form.targetDate || null}
								onChange={(range) =>
									setForm((prev) => ({
										...prev,
										startDate: range.startDate?.slice(0, 10) ?? "",
										targetDate: range.dueDate?.slice(0, 10) ?? "",
									}))
								}
							/>
						</div>

						<fieldset className="space-y-3 rounded-xl border border-border/50 bg-card/50 p-4">
							<legend className="px-1 text-xs font-semibold uppercase tracking-[0.08em] text-muted-foreground">
								{t("metric.title")}
							</legend>
							<div className="flex gap-2">
								<input
									maxLength={120}
									aria-label={t("metric.name")}
									placeholder={t("metric.namePlaceholder")}
									value={form.metricName}
									onChange={(e) => set("metricName", e.target.value)}
									className={FIELD}
								/>
								<input
									maxLength={24}
									aria-label={t("metric.unit")}
									placeholder={t("metric.unit")}
									value={form.metricUnit}
									onChange={(e) => set("metricUnit", e.target.value)}
									className={cn(FIELD, "w-24 shrink-0")}
								/>
							</div>
							<div className="flex items-end gap-2">
								{number("baseline")}
								{arrow}
								{number("current")}
								{arrow}
								{number("target")}
							</div>
							{progress === null ? (
								<p className="text-xs text-muted-foreground">
									{t("metric.incomplete")}
								</p>
							) : (
								<div className="flex items-center gap-3">
									<ProgressBar
										measure="outcome"
										label={t("progress.outcome")}
										ratio={progress}
										today={today}
										className="h-1.5 flex-1"
									/>
									<span className="shrink-0 text-xs font-medium tabular-nums">
										{t("pace.ofTheWay", { percent: percent(progress) })}
									</span>
								</div>
							)}
						</fieldset>
					</div>
					<div className="flex shrink-0 justify-end gap-2 border-t border-border/50 bg-muted/20 px-5 py-3">
						<Button type="button" variant="ghost" onClick={onClose}>
							{t("actions.cancel")}
						</Button>
						<Button
							type="submit"
							disabled={!form.title.trim() || save.isPending}
						>
							{initiative ? t("actions.save") : t("form.submit")}
						</Button>
					</div>
				</form>
			</DialogContent>
		</Dialog>
	);
}
