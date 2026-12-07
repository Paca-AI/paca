import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Checkbox } from "@/components/ui/checkbox";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import type {
	CustomFieldFilterConfig,
	FilterConfig,
	FilterEntry,
} from "@/lib/interaction-api";
import type { CustomFieldDefinition } from "@/lib/project-api";
import { cn } from "@/lib/utils";
import { TagSuggestions } from "./tag-suggestions";
import { ChipField } from "./task-detail/property-field/chip-field";

/*
 * The editors for a single filter value (a checklist, tags, a min–max range, a
 * custom field of any type). The view settings panel uses them to set a view's
 * saved filters, and the quick filter bar uses them to narrow the view on the fly.
 */

// ── Checklist row ─────────────────────────────────────────────────────────────

export function CheckRow({
	id,
	label,
	checked,
	onChange,
	indeterminate,
	bold,
	dot,
	icon,
}: {
	id: string;
	label: string;
	checked: boolean;
	onChange: () => void;
	indeterminate?: boolean;
	bold?: boolean;
	dot?: React.ReactNode;
	icon?: React.ReactNode;
}) {
	return (
		<label
			htmlFor={`check-${id}`}
			className="flex cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-xs transition-colors hover:bg-muted/40"
		>
			<Checkbox
				id={`check-${id}`}
				indeterminate={!!indeterminate}
				checked={checked}
				onCheckedChange={() => onChange()}
			/>
			{dot}
			{icon}
			<span className={cn("truncate", bold && "font-semibold")}>{label}</span>
		</label>
	);
}

// ── FilterConfig helpers ──────────────────────────────────────────────────────

export function filterConfigToIds(config: FilterConfig | undefined): string[] {
	if (!config || config.all) return [];
	return Object.entries(config.items ?? {})
		.filter(
			([, v]) =>
				v === true || (typeof v === "object" && (v as FilterConfig).all),
		)
		.map(([k]) => k);
}

export function idsToFilterConfig(ids: string[]): FilterConfig | undefined {
	if (ids.length === 0) return undefined;
	const items: Record<string, FilterEntry> = {};
	for (const id of ids) items[id] = true;
	return { all: false, items };
}

// ── Tags filter ────────────────────────────────────────────────────────────────

export function TagsFilterSection({
	projectId,
	tags,
	onChange,
}: {
	projectId: string;
	tags: string[];
	onChange: (tags: string[]) => void;
}) {
	const { t } = useTranslation("projects");
	const [input, setInput] = useState("");

	function handleAdd(tag: string) {
		const trimmed = tag.trim();
		if (!trimmed || tags.includes(trimmed)) return;
		onChange([...tags, trimmed]);
		setInput("");
	}

	function handleRemove(tag: string) {
		onChange(tags.filter((x) => x !== tag));
	}

	return (
		<div className="px-3 pb-3">
			<ChipField
				chips={tags.map((tag) => ({ key: tag, label: tag }))}
				onRemoveChip={handleRemove}
				canEdit
				addLabel={t("layout.viewSettings.tagsFilter.addTag")}
			>
				<form
					onSubmit={(e) => {
						e.preventDefault();
						handleAdd(input);
					}}
				>
					<input
						// biome-ignore lint/a11y/noAutofocus: intentional for popover
						autoFocus
						type="text"
						value={input}
						onChange={(e) => setInput(e.target.value)}
						placeholder={t("layout.viewSettings.tagsFilter.addTagPlaceholder")}
						className="w-full rounded-lg border border-border/50 bg-muted/25 px-3 py-2 text-sm placeholder:text-muted-foreground/90 focus:outline-none focus:ring-2 focus:ring-primary/20 focus:border-primary/40 transition-all duration-150"
						onKeyDown={(e) => {
							if (e.key === "Enter") {
								e.preventDefault();
								handleAdd(input);
							}
						}}
					/>
				</form>
				<TagSuggestions
					projectId={projectId}
					selected={tags}
					query={input}
					onPick={handleAdd}
				/>
			</ChipField>
		</div>
	);
}

// ── Custom field filters ──────────────────────────────────────────────────────

export function customFieldFilterCount(
	f: CustomFieldFilterConfig | undefined,
): number {
	if (!f) return 0;
	if (f.selector) return filterConfigToIds(f.selector).length;
	if (f.min != null || f.max != null) return 1;
	if (f.after || f.before) return 1;
	if (f.contains) return 1;
	return 0;
}

export function CustomFieldSelectorFilter({
	options,
	selectedIds,
	onChange,
	noOptionsLabel,
}: {
	options: { key: string; label: string }[];
	selectedIds: string[];
	onChange: (ids: string[]) => void;
	noOptionsLabel: string;
}) {
	const { t } = useTranslation("projects");
	const isAll = selectedIds.length === 0;

	if (options.length === 0) {
		return (
			<p className="px-3 pb-2 text-xs text-muted-foreground/90">
				{noOptionsLabel}
			</p>
		);
	}

	const toggle = (key: string) => {
		if (selectedIds.includes(key))
			onChange(selectedIds.filter((x) => x !== key));
		else onChange([...selectedIds, key]);
	};

	return (
		<div className="px-1 pb-3 space-y-0.5">
			<CheckRow
				id="cf-all"
				label={t("layout.viewSettings.customFieldFilter.allValues")}
				checked={isAll}
				bold
				onChange={() => onChange([])}
			/>
			{options.map((o) => (
				<CheckRow
					key={o.key}
					id={`cf-${o.key}`}
					label={o.label}
					checked={selectedIds.includes(o.key)}
					onChange={() => toggle(o.key)}
				/>
			))}
		</div>
	);
}

export function RangeFilterInput({
	kind,
	min,
	max,
	onChange,
}: {
	kind: "number" | "date";
	min?: string;
	max?: string;
	onChange: (min: string | undefined, max: string | undefined) => void;
}) {
	const { t } = useTranslation("projects");
	return (
		<div className="px-3 pb-3 flex items-center gap-2">
			<input
				type={kind === "number" ? "number" : "date"}
				value={min ?? ""}
				onChange={(e) => onChange(e.target.value || undefined, max)}
				placeholder={t("layout.viewSettings.customFieldFilter.min")}
				className="w-full min-w-0 rounded-md border border-border/50 bg-background px-2 py-1 text-xs outline-none transition-all hover:border-border/50 focus:border-primary/50 focus:ring-1 focus:ring-primary/20"
			/>
			<span className="shrink-0 text-xs text-muted-foreground/90">–</span>
			<input
				type={kind === "number" ? "number" : "date"}
				value={max ?? ""}
				onChange={(e) => onChange(min, e.target.value || undefined)}
				placeholder={t("layout.viewSettings.customFieldFilter.max")}
				className="w-full min-w-0 rounded-md border border-border/50 bg-background px-2 py-1 text-xs outline-none transition-all hover:border-border/50 focus:border-primary/50 focus:ring-1 focus:ring-primary/20"
			/>
		</div>
	);
}

export function CustomFieldContainsFilter({
	value,
	onChange,
}: {
	value?: string;
	onChange: (v: string | undefined) => void;
}) {
	const { t } = useTranslation("projects");
	const [localValue, setLocalValue] = useState(value ?? "");
	const debouncedOnChange = useDebouncedCallback(onChange, 300);

	useEffect(() => {
		setLocalValue(value ?? "");
	}, [value]);

	return (
		<div className="px-3 pb-3">
			<input
				type="text"
				value={localValue}
				onChange={(e) => {
					setLocalValue(e.target.value);
					debouncedOnChange(e.target.value || undefined);
				}}
				placeholder={t(
					"layout.viewSettings.customFieldFilter.containsPlaceholder",
				)}
				className="w-full min-w-0 rounded-md border border-border/50 bg-background px-2 py-1 text-xs outline-none transition-all hover:border-border/50 focus:border-primary/50 focus:ring-1 focus:ring-primary/20"
			/>
		</div>
	);
}

export function CustomFieldFilterSection({
	cf,
	value,
	onChange,
}: {
	cf: CustomFieldDefinition;
	value: CustomFieldFilterConfig | undefined;
	onChange: (next: CustomFieldFilterConfig | undefined) => void;
}) {
	const { t } = useTranslation("projects");

	if (cf.field_type === "select" || cf.field_type === "multi_select") {
		const selectedIds = filterConfigToIds(value?.selector);
		return (
			<CustomFieldSelectorFilter
				options={cf.options.map((opt) => ({
					key: opt.value,
					label: opt.value,
				}))}
				selectedIds={selectedIds}
				noOptionsLabel={t("layout.viewSettings.customFieldFilter.noOptions")}
				onChange={(ids) => {
					const selector = idsToFilterConfig(ids);
					onChange(selector ? { selector } : undefined);
				}}
			/>
		);
	}

	if (cf.field_type === "boolean") {
		const selectedIds = filterConfigToIds(value?.selector);
		return (
			<CustomFieldSelectorFilter
				options={[
					{ key: "true", label: t("viewUtils.groups.yes") },
					{ key: "false", label: t("viewUtils.groups.no") },
				]}
				selectedIds={selectedIds}
				noOptionsLabel=""
				onChange={(ids) => {
					const selector = idsToFilterConfig(ids);
					onChange(selector ? { selector } : undefined);
				}}
			/>
		);
	}

	if (cf.field_type === "number") {
		return (
			<RangeFilterInput
				kind="number"
				min={value?.min != null ? String(value.min) : undefined}
				max={value?.max != null ? String(value.max) : undefined}
				onChange={(min, max) => {
					const next: CustomFieldFilterConfig = {
						min: min !== undefined ? Number(min) : undefined,
						max: max !== undefined ? Number(max) : undefined,
					};
					onChange(next.min == null && next.max == null ? undefined : next);
				}}
			/>
		);
	}

	if (cf.field_type === "date") {
		return (
			<RangeFilterInput
				kind="date"
				min={value?.after}
				max={value?.before}
				onChange={(after, before) => {
					const next: CustomFieldFilterConfig = { after, before };
					onChange(!next.after && !next.before ? undefined : next);
				}}
			/>
		);
	}

	// text / url / long_text
	return (
		<CustomFieldContainsFilter
			value={value?.contains}
			onChange={(contains) => onChange(contains ? { contains } : undefined)}
		/>
	);
}
