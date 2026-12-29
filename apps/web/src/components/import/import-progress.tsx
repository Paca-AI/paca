import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
	AlertCircle,
	ArrowRight,
	CheckCircle2,
	Loader2,
	RotateCcw,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { ReportIssueButton } from "@/components/report-issue-button";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
	type ImportNote,
	importPercent,
	isImportActive,
	type ProjectImport,
	projectImportQueryKey,
	projectImportQueryOptions,
	retryProjectImport,
} from "@/lib/import-api";

/** An import's progress while it runs, and its report once it settles. */
export function ImportProgress({
	projectId,
	importId,
}: {
	projectId: string;
	importId: string;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { data, isLoading, isError, error } = useQuery(
		projectImportQueryOptions(projectId, importId),
	);
	const retry = useMutation({
		mutationFn: () => retryProjectImport(projectId, importId),
		onSuccess: (imp) =>
			queryClient.setQueryData(projectImportQueryKey(projectId, importId), imp),
	});

	if (isLoading) {
		return <Skeleton className="h-40 w-full rounded-xl" />;
	}
	if (isError || !data) {
		return (
			<div className="flex flex-col items-center gap-2 rounded-xl border border-destructive/20 bg-destructive/5 py-10 text-center">
				<AlertCircle className="size-6 text-destructive/40" />
				<p className="text-sm font-medium text-destructive">
					{t("import.progress.loadError")}
				</p>
				<ReportIssueButton error={error} />
			</div>
		);
	}

	const active = isImportActive(data);
	const percent = importPercent(data.progress);

	return (
		<div className="space-y-6">
			<section className="space-y-4 rounded-xl border border-border/60 p-5">
				<div className="flex items-start justify-between gap-3">
					<div className="min-w-0">
						<p className="text-sm font-semibold">
							{t("import.progress.title", { key: data.source_key })}
						</p>
						<p className="font-[JetBrains_Mono,monospace] text-xs text-muted-foreground">
							{data.source_site}
						</p>
					</div>
					<StatusBadge imp={data} />
				</div>

				{active ? (
					<div className="space-y-2">
						<p className="flex items-center gap-1.5 text-sm">
							<Loader2 className="size-3.5 animate-spin text-primary" />
							{t(`import.progress.phase.${data.phase}`)}
						</p>
						<Progress
							value={percent}
							aria-label={t("import.progress.issues", {
								done: data.progress.issues_done,
								total: data.progress.issues_total,
							})}
						/>
						{data.progress.issues_total > 0 ? (
							<p className="text-xs tabular-nums text-muted-foreground">
								{t("import.progress.issues", {
									done: data.progress.issues_done,
									total: data.progress.issues_total,
								})}
							</p>
						) : null}
						<p className="text-xs text-muted-foreground">
							{t("import.progress.background")}
						</p>
					</div>
				) : null}

				{data.status === "failed" ? (
					<div className="space-y-3">
						<p
							role="alert"
							className="flex items-start gap-1.5 rounded-lg bg-destructive/10 px-3 py-2 text-sm text-destructive"
						>
							<AlertCircle className="mt-0.5 size-4 shrink-0" />
							{data.error_message || t("import.progress.failed")}
						</p>
						{retry.isError ? (
							<p className="text-xs text-destructive">
								{t("import.progress.retryError")}
							</p>
						) : null}
						<Button
							size="sm"
							variant="outline"
							className="gap-1.5"
							disabled={retry.isPending}
							onClick={() => retry.mutate()}
						>
							{retry.isPending ? (
								<Spinner aria-hidden="true" className="size-3.5" />
							) : (
								<RotateCcw className="size-3.5" />
							)}
							{t("import.progress.retry")}
						</Button>
					</div>
				) : null}

				<Counts imp={data} />

				{data.status !== "pending" ? (
					<Button
						size="sm"
						variant={data.status === "completed" ? "default" : "outline"}
						className="gap-1.5"
						nativeButton={false}
						render={<Link to="/projects/$projectId" params={{ projectId }} />}
					>
						{t("import.progress.openProject")}
						<ArrowRight className="size-3.5" />
					</Button>
				) : null}
			</section>

			{data.status === "completed" || data.status === "failed" ? (
				<Report imp={data} />
			) : null}
		</div>
	);
}

function StatusBadge({ imp }: { imp: ProjectImport }) {
	const { t } = useTranslation("projects");
	const label = t(`import.progress.status.${imp.status}`);
	if (imp.status === "completed") {
		return (
			<Badge className="gap-1 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400">
				<CheckCircle2 className="size-3" />
				{label}
			</Badge>
		);
	}
	if (imp.status === "failed") {
		return <Badge variant="destructive">{label}</Badge>;
	}
	return <Badge variant="secondary">{label}</Badge>;
}

function Counts({ imp }: { imp: ProjectImport }) {
	const { t } = useTranslation("projects");
	const p = imp.progress;
	const items = [
		["issuesImported", p.issues_done],
		["comments", p.comments],
		["sprints", p.sprints],
		["links", p.links],
		["attachments", p.attachments ?? 0],
		["fields", p.fields ?? 0],
		["members", p.members],
	] as const;
	return (
		<dl className="grid grid-cols-2 gap-3 sm:grid-cols-3">
			{items.map(([key, value]) => (
				<div key={key} className="rounded-lg bg-muted/30 px-3 py-2">
					<dt className="text-[11px] text-muted-foreground">
						{t(`import.progress.counts.${key}`)}
					</dt>
					<dd className="text-lg font-semibold tabular-nums">{value}</dd>
				</div>
			))}
		</dl>
	);
}

function Report({ imp }: { imp: ProjectImport }) {
	const { t } = useTranslation("projects");
	// Who can see an issue comes before how it looks.
	const all = imp.report.notes ?? [];
	const notes = [
		...all.filter((n) => n.code === "security_dropped"),
		...all.filter((n) => n.code !== "security_dropped"),
	];
	const unmatched = imp.report.unmatched_people ?? [];

	return (
		<section className="space-y-4">
			<h2 className="text-sm font-semibold">{t("import.report.title")}</h2>
			{notes.length === 0 && unmatched.length === 0 ? (
				<p className="text-sm text-muted-foreground">
					{t("import.report.empty")}
				</p>
			) : null}
			{notes.length > 0 ? (
				<ul className="divide-y divide-border/50 rounded-xl border border-border/60">
					{notes.map((n) => (
						<NoteRow key={`${n.code}/${n.detail ?? ""}`} note={n} />
					))}
				</ul>
			) : null}
			{unmatched.length > 0 ? (
				<div className="space-y-2">
					<p className="text-sm font-medium">{t("import.report.unmatched")}</p>
					<p className="text-xs text-muted-foreground">
						{t("import.report.unmatchedHint")}
					</p>
					<div className="flex flex-wrap gap-1">
						{unmatched.map((p) => (
							<Badge
								key={p.account_id}
								variant="secondary"
								className="font-normal"
							>
								{p.name}
							</Badge>
						))}
					</div>
				</div>
			) : null}
			<p className="text-xs text-muted-foreground">
				{t("import.report.never")}
			</p>
		</section>
	);
}

function NoteRow({ note }: { note: ImportNote }) {
	const { t } = useTranslation("projects");
	return (
		<li className="flex items-center justify-between gap-3 px-3 py-2 text-sm">
			<span className="min-w-0">
				{t(`import.report.notes.${note.code}`, {
					defaultValue: note.code,
				})}
				{note.detail ? (
					<span className="ml-1.5 font-[JetBrains_Mono,monospace] text-xs text-muted-foreground">
						{note.detail}
					</span>
				) : null}
			</span>
			<span className="shrink-0 tabular-nums text-muted-foreground">
				{note.count}
			</span>
		</li>
	);
}
