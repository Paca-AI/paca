import { useMutation } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import { type Initiative, updateInitiative } from "@/lib/initiative-api";
import { cn } from "@/lib/utils";
import {
	daysUntil,
	elapsedShare,
	formatDay,
	isOverdue,
	percent,
} from "./initiative-meta";
import { MetricFields, metricForm, metricPayload } from "./metric-fields";
import { PILL } from "./pills";
import { ProgressBar } from "./progress-bar";
import { useInvalidateInitiatives } from "./use-invalidate-initiatives";

/** A metric value in its unit: "61%", "1,200 users". */
export function formatValue(
	value: number,
	unit: string | null,
	locale: string,
): string {
	const n = value.toLocaleString(locale);
	if (!unit) return n;
	return unit === "%" ? `${n}%` : `${n} ${unit}`;
}

/** One lane of the progress card: a property row whose value is a track on
 *  the shared scale, with the reading beside it. */
function Lane({
	name,
	note,
	reading,
	children,
}: {
	name: string;
	note?: React.ReactNode;
	reading: React.ReactNode;
	children: React.ReactNode;
}) {
	return (
		<div className="grid items-center gap-x-4 gap-y-2 px-4 py-3 md:grid-cols-[9.5rem_minmax(0,1fr)_11rem]">
			<div className="min-w-0">
				<h4 className="break-words text-sm font-medium text-muted-foreground">
					{name}
				</h4>
				{note && <p className="text-xs text-muted-foreground/90">{note}</p>}
			</div>
			<div className="min-w-0">{children}</div>
			<div className="text-sm font-medium md:text-right">{reading}</div>
		</div>
	);
}

/** Outcome, work and time on one axis, with today drawn across the lanes. */
export function PaceChart({
	initiative,
	canWrite,
}: {
	initiative: Initiative;
	canWrite: boolean;
}) {
	const { t, i18n } = useTranslation("initiatives");
	const { metric, work, start_date, target_date, status } = initiative;
	const today = elapsedShare(initiative);
	const overdue = isOverdue(initiative);
	const day = (d: string) => formatDay(d, i18n.language);
	const value = (v: number) => formatValue(v, metric.unit, i18n.language);
	const workRatio = work.total ? work.done / work.total : null;
	const hasMetric =
		metric.name !== null || metric.baseline !== null || metric.target !== null;
	const open = status !== "completed" && status !== "canceled";

	return (
		<section
			aria-label={t("detail.progress")}
			className="divide-y divide-border/50 overflow-hidden rounded-xl border border-border/50 bg-card/50"
		>
			<Lane
				name={metric.name || t("metric.title")}
				note={
					metric.updated_at &&
					t("metric.updatedAt", {
						date: new Date(metric.updated_at).toLocaleDateString(i18n.language),
					})
				}
				reading={
					<div className="flex flex-wrap items-center gap-2 md:justify-end">
						{metric.current !== null && (
							<span className="text-lg font-bold tabular-nums">
								{value(metric.current)}
							</span>
						)}
						{canWrite && hasMetric && <UpdateValue initiative={initiative} />}
						{canWrite && (
							<EditMetric
								initiative={initiative}
								label={hasMetric ? t("metric.edit") : t("pace.setMetric")}
							/>
						)}
					</div>
				}
			>
				<ProgressBar
					measure="outcome"
					label={t("progress.outcome")}
					ratio={metric.progress}
					today={today}
				/>
				<div className="mt-1.5 flex justify-between gap-3 text-xs tabular-nums text-muted-foreground">
					{metric.progress === null ? (
						<span>
							{hasMetric ? t("metric.incomplete") : t("pace.noMetric")}
						</span>
					) : (
						<>
							<span>{metric.baseline !== null && value(metric.baseline)}</span>
							<span className="font-medium text-foreground">
								{t("pace.ofTheWay", { percent: percent(metric.progress) })}
							</span>
							<span>{metric.target !== null && value(metric.target)}</span>
						</>
					)}
				</div>
			</Lane>

			<Lane
				name={t("progress.work")}
				note={work.partial && work.total > 0 && t("work.partial")}
				reading={
					workRatio !== null ? (
						<>
							<span className="text-lg font-bold tabular-nums">
								{percent(workRatio)}%
							</span>
							<span className="block text-xs text-muted-foreground">
								{t("progress.tasksDone", {
									done: work.done,
									total: work.total,
								})}
							</span>
						</>
					) : (
						<span className="text-muted-foreground">
							{work.partial ? t("work.allHidden") : t("work.none")}
						</span>
					)
				}
			>
				<ProgressBar
					measure="work"
					label={t("progress.work")}
					ratio={workRatio}
					today={today}
				/>
			</Lane>

			<Lane
				name={t("pace.time")}
				note={
					today !== null && (
						<span className="flex items-center gap-1.5">
							<span aria-hidden className="h-3 w-0.5 bg-foreground" />
							{t("pace.today")}
						</span>
					)
				}
				reading={
					target_date ? (
						<span className={cn(overdue && "font-semibold text-destructive")}>
							{!open
								? day(target_date)
								: overdue
									? t("pace.daysOver", { count: -daysUntil(target_date) })
									: start_date && daysUntil(start_date) > 0
										? t("pace.startsIn", { count: daysUntil(start_date) })
										: t("pace.daysLeft", { count: daysUntil(target_date) })}
						</span>
					) : (
						<span className="text-muted-foreground">{t("pace.noTarget")}</span>
					)
				}
			>
				<ProgressBar
					measure="time"
					label={t("pace.time")}
					ratio={today}
					today={today}
				/>
				<div className="mt-1.5 flex justify-between gap-3 text-xs text-muted-foreground">
					<span>{start_date ? day(start_date) : t("pace.noStart")}</span>
					<span>{target_date ? day(target_date) : t("pace.noTarget")}</span>
				</div>
			</Lane>
		</section>
	);
}

/** Records today's reading of the metric without opening the whole form. */
function UpdateValue({ initiative }: { initiative: Initiative }) {
	const { t } = useTranslation("initiatives");
	const invalidate = useInvalidateInitiatives();
	const [open, setOpen] = useState(false);
	const [draft, setDraft] = useState("");
	const save = useMutation({
		mutationFn: (current: number) =>
			updateInitiative(initiative.id, { metric: { current } }),
		meta: { success: "updated", subject: "initiative" },
		onSuccess: async () => {
			await invalidate();
			setOpen(false);
		},
	});
	const submit = (e: FormEvent) => {
		e.preventDefault();
		const next = Number(draft);
		if (draft.trim() !== "" && Number.isFinite(next)) save.mutate(next);
	};

	return (
		<Popover
			open={open}
			onOpenChange={(next) => {
				setOpen(next);
				if (next) setDraft(String(initiative.metric.current ?? ""));
			}}
		>
			<PopoverTrigger className={PILL}>{t("pace.update")}</PopoverTrigger>
			<PopoverContent align="end" className="w-56">
				<form onSubmit={submit} className="flex gap-2">
					<Input
						type="number"
						step="any"
						autoFocus
						aria-label={t("metric.current")}
						value={draft}
						onChange={(e) => setDraft(e.target.value)}
					/>
					<Button type="submit" disabled={!draft.trim() || save.isPending}>
						{t("actions.save")}
					</Button>
				</form>
			</PopoverContent>
		</Popover>
	);
}

/** Defines the metric, or changes it, where it is shown. */
function EditMetric({
	initiative,
	label,
}: {
	initiative: Initiative;
	label: string;
}) {
	const { t } = useTranslation("initiatives");
	const invalidate = useInvalidateInitiatives();
	const [open, setOpen] = useState(false);
	const [form, setForm] = useState(() => metricForm(initiative.metric));
	const save = useMutation({
		mutationFn: () =>
			updateInitiative(initiative.id, {
				metric: metricPayload(form, initiative.metric),
			}),
		meta: { success: "updated", subject: "initiative" },
		onSuccess: async () => {
			await invalidate();
			setOpen(false);
		},
	});
	const submit = (e: FormEvent) => {
		e.preventDefault();
		save.mutate();
	};

	return (
		<Popover
			open={open}
			onOpenChange={(next) => {
				setOpen(next);
				if (next) setForm(metricForm(initiative.metric));
			}}
		>
			<PopoverTrigger className={PILL}>{label}</PopoverTrigger>
			<PopoverContent align="end" className="w-96 max-w-[calc(100vw-2rem)]">
				<form onSubmit={submit} className="space-y-3 text-left">
					<MetricFields
						form={form}
						onChange={(key, value) =>
							setForm((prev) => ({ ...prev, [key]: value }))
						}
					/>
					<div className="flex justify-end gap-2">
						<Button
							type="button"
							variant="ghost"
							size="sm"
							onClick={() => setOpen(false)}
						>
							{t("actions.cancel")}
						</Button>
						<Button type="submit" size="sm" disabled={save.isPending}>
							{t("actions.save")}
						</Button>
					</div>
				</form>
			</PopoverContent>
		</Popover>
	);
}
