// The create dialog. It reads like the page it makes: a title written in
// place, the properties as pills, then the measure of success.

import { useMutation } from "@tanstack/react-query";
import { Target } from "lucide-react";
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
} from "@/lib/initiative-api";
import { elapsedShare, percent } from "./initiative-meta";
import {
	MetricFields,
	type MetricForm,
	metricForm,
	metricPayload,
	parseNum,
} from "./metric-fields";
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
	metric: MetricForm;
}

function toPayload(form: FormState): InitiativePayload {
	return {
		title: form.title.trim(),
		status: form.status,
		importance: form.importance,
		owner_id: form.ownerId || null,
		start_date: form.startDate || null,
		target_date: form.targetDate || null,
		metric: metricPayload(form.metric),
	};
}

/** Creates an initiative; afterwards every field is edited on its page. Mounted
 *  only while open, so every opening starts empty. */
export function InitiativeFormDialog({
	defaultStatus = "proposed",
	onClose,
	onSaved,
}: {
	defaultStatus?: InitiativeStatus;
	onClose: () => void;
	onSaved?: (saved: Initiative) => void;
}) {
	const { t } = useTranslation("initiatives");
	const { t: tProjects } = useTranslation("projects");
	const [form, setForm] = useState<FormState>(() => ({
		title: "",
		status: defaultStatus,
		importance: 0,
		ownerId: "",
		startDate: "",
		targetDate: "",
		metric: metricForm(),
	}));
	const editor = useRef<CommentEditorHandle>(null);
	const invalidate = useInvalidateInitiatives();
	const set = <K extends keyof FormState>(key: K, value: FormState[K]) =>
		setForm((prev) => ({ ...prev, [key]: value }));

	const save = useMutation({
		mutationFn: () => {
			const payload = toPayload(form);
			const blocks = editor.current?.getBlocks() ?? [];
			return createInitiative(
				blocks.length > 0 ? { ...payload, description: blocks } : payload,
			);
		},
		meta: { success: "created", subject: "initiative" },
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
		parseNum(form.metric.baseline),
		parseNum(form.metric.target),
		parseNum(form.metric.current),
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

	return (
		<Dialog open onOpenChange={(open) => !open && onClose()}>
			<DialogContent
				flush
				className="flex max-h-[90vh] flex-col gap-0 overflow-hidden sm:max-w-2xl"
			>
				<DialogHeader className="border-b border-border/50 bg-muted/20 px-5 py-3">
					<DialogTitle className="flex items-center gap-2 text-sm font-semibold text-muted-foreground">
						<Target aria-hidden className="size-3.5" />
						{t("form.createTitle")}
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
						<div className="-mx-3 min-h-16 [&_.bn-editor]:min-h-16">
							<CommentEditor ref={editor} />
						</div>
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
							<MetricFields
								form={form.metric}
								onChange={(key, value) =>
									setForm((prev) => ({
										...prev,
										metric: { ...prev.metric, [key]: value },
									}))
								}
							/>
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
							{t("form.submit")}
						</Button>
					</div>
				</form>
			</DialogContent>
		</Dialog>
	);
}
