// The inputs of a success metric, shared by the create dialog and the editor on
// the initiative page.

import { ArrowRight } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { InitiativeMetric, InitiativePayload } from "@/lib/initiative-api";
import { cn } from "@/lib/utils";

/** The metric as typed: numbers stay text until they are sent. */
export interface MetricForm {
	name: string;
	unit: string;
	baseline: string;
	current: string;
	target: string;
}

const text = (v: number | null | undefined) => (v == null ? "" : String(v));

export const parseNum = (v: string) => (v.trim() === "" ? null : Number(v));

export function metricForm(metric?: InitiativeMetric): MetricForm {
	return {
		name: metric?.name ?? "",
		unit: metric?.unit ?? "",
		baseline: text(metric?.baseline),
		current: text(metric?.current),
		target: text(metric?.target),
	};
}

/** The request for a form. The current value is sent only when it differs from
 *  the stored one, because sending it records when the metric was updated. */
export function metricPayload(
	form: MetricForm,
	stored?: InitiativeMetric,
): NonNullable<InitiativePayload["metric"]> {
	const current = parseNum(form.current);
	return {
		name: form.name.trim() || null,
		unit: form.unit.trim() || null,
		baseline: parseNum(form.baseline),
		target: parseNum(form.target),
		...(current !== (stored?.current ?? null) ? { current } : {}),
	};
}

export const FIELD =
	"w-full min-w-0 rounded-lg border border-border/50 bg-muted/15 px-3 py-2 text-sm font-medium outline-none placeholder:text-muted-foreground/90 focus:border-primary/40 focus:ring-2 focus:ring-primary/15";

export function MetricFields({
	form,
	onChange,
}: {
	form: MetricForm;
	onChange: (key: keyof MetricForm, value: string) => void;
}) {
	const { t } = useTranslation("initiatives");
	const number = (key: "baseline" | "current" | "target") => (
		<label className="flex min-w-0 flex-1 flex-col gap-1">
			<span className="text-xs font-medium text-muted-foreground">
				{t(`metric.${key}`)}
			</span>
			<input
				type="number"
				step="any"
				value={form[key]}
				onChange={(e) => onChange(key, e.target.value)}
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
		<>
			<div className="flex gap-2">
				<input
					maxLength={120}
					aria-label={t("metric.name")}
					placeholder={t("metric.namePlaceholder")}
					value={form.name}
					onChange={(e) => onChange("name", e.target.value)}
					className={FIELD}
				/>
				<input
					maxLength={24}
					aria-label={t("metric.unit")}
					placeholder={t("metric.unit")}
					value={form.unit}
					onChange={(e) => onChange("unit", e.target.value)}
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
		</>
	);
}
