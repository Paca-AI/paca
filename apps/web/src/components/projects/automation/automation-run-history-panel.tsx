import { useQuery } from "@tanstack/react-query";
import {
	CheckCircle2,
	ChevronDown,
	ChevronRight,
	Circle,
	XCircle,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import {
	type AutomationRun,
	type AutomationRunStep,
	automationRunStepsQueryOptions,
} from "@/lib/automation-api";
import { formatDate } from "@/lib/format-date";
import { timeAgo } from "@/lib/time-ago";
import { cn } from "@/lib/utils";

interface AutomationRunHistoryPanelProps {
	projectId: string;
	automationId: string;
	runs: AutomationRun[];
	/** Paging state for the run list: older runs load on scroll or click. */
	pagination: {
		hasMore: boolean;
		isLoadingMore: boolean;
		isError?: boolean;
		onLoadMore: () => void;
	};
	nodeLabel: (nodeId: string) => string;
}

const RUN_STATUS_ICON = {
	running: Circle,
	completed: CheckCircle2,
	failed: XCircle,
};

const STEP_STATUS_ICON = {
	completed: CheckCircle2,
	failed: XCircle,
	skipped: Circle,
};

const MAX_STRING_LENGTH = 500;
const MAX_SNAPSHOT_CHARS = 2000;
const MAX_ERROR_CHARS = 1000;
const MAX_DEPTH = 6;

const SENSITIVE_KEY_PATTERN =
	/(^|[_-])(authorization|proxy-authorization|cookie|set-cookie|api[-_]?key|secret|password|passwd|pwd|private[-_]?key|credential|access[-_]?token|refresh[-_]?token|bearer|token)($|[_-])/i;
const SENSITIVE_VALUE_PATTERN = /^(Bearer|Basic)\s+\S+/i;
const INLINE_AUTH_PATTERN = /\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+/gi;
const INLINE_SECRET_KV_PATTERN =
	/("(?:authorization|proxy-authorization|cookie|set-cookie|api[-_]?key|secret|password|passwd|pwd|private[-_]?key|credential|access[-_]?token|refresh[-_]?token|token)"\s*:\s*)"[^"]*"/gi;

function isSensitiveKey(key: string): boolean {
	return SENSITIVE_KEY_PATTERN.test(key);
}

function sanitizeValue(
	value: unknown,
	depth: number,
	seen: WeakSet<object>,
): unknown {
	if (value === null || value === undefined) return value;
	if (typeof value === "string") {
		if (SENSITIVE_VALUE_PATTERN.test(value.trim())) {
			return "[REDACTED]";
		}
		if (value.length > MAX_STRING_LENGTH) {
			return `${value.slice(0, MAX_STRING_LENGTH)}… (${value.length} chars)`;
		}
		return value;
	}
	if (typeof value !== "object") return value;
	if (depth >= MAX_DEPTH) return "[Truncated]";
	if (seen.has(value)) return "[Circular]";
	seen.add(value);

	if (Array.isArray(value)) {
		return value.map((item) => sanitizeValue(item, depth + 1, seen));
	}

	const out: Record<string, unknown> = {};
	for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
		out[k] = isSensitiveKey(k)
			? "[REDACTED]"
			: sanitizeValue(v, depth + 1, seen);
	}
	return out;
}

/**
 * Formats a step snapshot for display: redacts sensitive keys/headers,
 * truncates oversized strings and payloads, and returns null for empty objects.
 */
export function formatStepSnapshot(
	snapshot: Record<string, unknown> | null | undefined,
): string | null {
	if (!snapshot || Object.keys(snapshot).length === 0) return null;
	const sanitized = sanitizeValue(snapshot, 0, new WeakSet());
	const formatted = JSON.stringify(sanitized, null, 2);
	if (!formatted) return null;
	if (formatted.length > MAX_SNAPSHOT_CHARS) {
		return `${formatted.slice(0, MAX_SNAPSHOT_CHARS)}\n… (truncated)`;
	}
	return formatted;
}

/**
 * Sanitizes and truncates a step error message so echoed upstream response
 * bodies cannot leak credentials or overflow the panel.
 */
export function formatStepError(error: string | undefined): string | null {
	const trimmed = error?.trim();
	if (!trimmed) return null;
	const redacted = trimmed
		.replace(INLINE_AUTH_PATTERN, "$1 [REDACTED]")
		.replace(INLINE_SECRET_KV_PATTERN, '$1"[REDACTED]"');
	if (redacted.length > MAX_ERROR_CHARS) {
		return `${redacted.slice(0, MAX_ERROR_CHARS)}… (truncated)`;
	}
	return redacted;
}

function extractSkipReason(
	step: AutomationRunStep,
	defaultSkippedLabel: string,
): string | null {
	if (step.status !== "skipped") return null;
	const errorText = formatStepError(step.error);
	if (errorText) return errorText;
	const out = step.output_snapshot;
	if (!out) return null;
	for (const key of ["reason", "skip_reason", "message"]) {
		const val = out[key];
		if (typeof val === "string" && val.trim()) {
			return val.trim();
		}
	}
	if (out.applied === false) {
		return defaultSkippedLabel;
	}
	return null;
}

function formatExecutedAt(iso: string): string {
	return (
		formatDate(iso, { dateStyle: "medium", timeStyle: "medium" }) || iso
	);
}

export function AutomationRunHistoryPanel({
	projectId,
	automationId,
	runs,
	pagination,
	nodeLabel,
}: AutomationRunHistoryPanelProps) {
	const { t } = useTranslation("projects");
	const { t: tCommon } = useTranslation("common");
	const [expandedRunId, setExpandedRunId] = useState<string | null>(null);

	if (runs.length === 0) {
		return (
			<div className="flex flex-1 items-center justify-center p-10 text-sm text-muted-foreground">
				{t("automation.runHistory.empty")}
			</div>
		);
	}

	return (
		<div className="flex-1 overflow-y-auto p-4 space-y-2">
			{runs.map((run) => {
				const Icon = RUN_STATUS_ICON[run.status];
				const expanded = expandedRunId === run.id;
				return (
					<div
						key={run.id}
						className="rounded-lg border border-border/60 bg-card overflow-hidden"
					>
						<button
							type="button"
							onClick={() => setExpandedRunId(expanded ? null : run.id)}
							className="flex w-full items-center gap-2 px-3 py-2.5 text-left hover:bg-muted/40"
						>
							{expanded ? (
								<ChevronDown className="size-3.5 shrink-0 text-muted-foreground" />
							) : (
								<ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
							)}
							<Icon
								className={cn(
									"size-3.5 shrink-0",
									run.status === "completed" && "text-success",
									run.status === "failed" && "text-destructive",
									run.status === "running" &&
										"text-muted-foreground animate-pulse",
								)}
							/>
							<span className="text-xs font-medium flex-1">
								{t(`automation.runHistory.status.${run.status}`)}
							</span>
							<span className="text-xs text-muted-foreground">
								{t("automation.runHistory.startedAt", {
									time: timeAgo(run.started_at, tCommon),
								})}
							</span>
						</button>
						{expanded && (
							<RunSteps
								projectId={projectId}
								automationId={automationId}
								runId={run.id}
								nodeLabel={nodeLabel}
							/>
						)}
					</div>
				);
			})}
			<LoadMoreSentinel
				hasMore={pagination.hasMore}
				isLoadingMore={pagination.isLoadingMore}
				isError={pagination.isError}
				onLoadMore={pagination.onLoadMore}
			/>
		</div>
	);
}

function RunSteps({
	projectId,
	automationId,
	runId,
	nodeLabel,
}: {
	projectId: string;
	automationId: string;
	runId: string;
	nodeLabel: (nodeId: string) => string;
}) {
	const { data: steps = [], isLoading } = useQuery(
		automationRunStepsQueryOptions(projectId, automationId, runId),
	);

	if (isLoading) {
		return <div className="px-3 py-2 text-xs text-muted-foreground">…</div>;
	}

	return (
		<div className="border-t border-border/60 divide-y divide-border/60">
			{steps.map((step) => (
				<RunStepRow
					key={step.id}
					step={step}
					label={nodeLabel(step.node_id)}
				/>
			))}
		</div>
	);
}

function RunStepRow({
	step,
	label,
}: {
	step: AutomationRunStep;
	label: string;
}) {
	const { t } = useTranslation("projects");
	const { t: tCommon } = useTranslation("common");
	const Icon = STEP_STATUS_ICON[step.status];

	const formattedInput = formatStepSnapshot(step.input_snapshot);
	const formattedOutput = formatStepSnapshot(step.output_snapshot);
	const skipReason = extractSkipReason(
		step,
		t("automation.runHistory.stepStatus.skipped"),
	);
	const errorMessage =
		step.status !== "skipped" ? formatStepError(step.error) : null;
	const hasExpandableDetails = Boolean(
		errorMessage || skipReason || formattedInput || formattedOutput,
	);
	const [expanded, setExpanded] = useState(step.status === "failed");

	return (
		<div className="px-3 py-2" data-testid={`run-step-${step.id}`}>
			<div className="flex items-center gap-2">
				{hasExpandableDetails ? (
					<button
						type="button"
						onClick={() => setExpanded((prev) => !prev)}
						aria-expanded={expanded}
						className="flex flex-1 min-w-0 items-center gap-2 text-left hover:text-foreground"
					>
						{expanded ? (
							<ChevronDown className="size-3 shrink-0 text-muted-foreground" />
						) : (
							<ChevronRight className="size-3 shrink-0 text-muted-foreground" />
						)}
						<Icon
							className={cn(
								"size-3 shrink-0",
								step.status === "completed" && "text-success",
								step.status === "failed" && "text-destructive",
								step.status === "skipped" && "text-muted-foreground",
							)}
						/>
						<span className="text-xs flex-1 truncate">{label}</span>
					</button>
				) : (
					<div className="flex flex-1 min-w-0 items-center gap-2 pl-5">
						<Icon
							className={cn(
								"size-3 shrink-0",
								step.status === "completed" && "text-success",
								step.status === "failed" && "text-destructive",
								step.status === "skipped" && "text-muted-foreground",
							)}
						/>
						<span className="text-xs flex-1 truncate">{label}</span>
					</div>
				)}
				{step.executed_at && (
					<span
						className="text-[10px] text-muted-foreground shrink-0"
						title={formatExecutedAt(step.executed_at)}
					>
						{timeAgo(step.executed_at, tCommon)}
					</span>
				)}
				<span
					className={cn(
						"text-[10px] font-mono shrink-0",
						step.status === "failed"
							? "text-destructive"
							: "text-muted-foreground",
					)}
				>
					{t(`automation.runHistory.stepStatus.${step.status}`)}
				</span>
			</div>

			{expanded && hasExpandableDetails && (
				<div className="mt-2 ml-5 space-y-2 text-xs">
					{errorMessage && (
						<div className="rounded-md border border-destructive/30 bg-destructive/5 px-2.5 py-1.5">
							<div className="text-[10px] font-semibold uppercase tracking-wide text-destructive mb-0.5">
								{t("automation.runHistory.stepDetails.error")}
							</div>
							<pre className="max-h-48 overflow-auto font-mono text-[11px] text-destructive whitespace-pre-wrap break-words">
								{errorMessage}
							</pre>
						</div>
					)}

					{skipReason && (
						<div className="rounded-md border border-border/60 bg-muted/30 px-2.5 py-1.5">
							<div className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground mb-0.5">
								{t("automation.runHistory.stepDetails.skipReason")}
							</div>
							<p className="text-[11px] text-muted-foreground whitespace-pre-wrap break-words">
								{skipReason}
							</p>
						</div>
					)}

					{formattedOutput && (
						<div className="rounded-md border border-border/60 bg-muted/20 px-2.5 py-1.5">
							<div className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground mb-0.5">
								{t("automation.runHistory.stepDetails.output")}
							</div>
							<pre className="max-h-48 overflow-auto font-mono text-[11px] text-foreground/90 whitespace-pre-wrap break-words">
								{formattedOutput}
							</pre>
						</div>
					)}

					{formattedInput && (
						<div className="rounded-md border border-border/60 bg-muted/20 px-2.5 py-1.5">
							<div className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground mb-0.5">
								{t("automation.runHistory.stepDetails.input")}
							</div>
							<pre className="max-h-48 overflow-auto font-mono text-[11px] text-foreground/90 whitespace-pre-wrap break-words">
								{formattedInput}
							</pre>
						</div>
					)}

					{step.executed_at && (
						<div className="text-[10px] text-muted-foreground">
							{t("automation.runHistory.stepDetails.executedAt", {
								time: formatExecutedAt(step.executed_at),
							})}
						</div>
					)}
				</div>
			)}
		</div>
	);
}
