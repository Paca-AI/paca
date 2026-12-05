import { useInfiniteQuery, useMutation } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, Download } from "lucide-react";
import { Fragment, useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import {
	Card,
	CardContent,
	CardDescription,
	CardHeader,
	CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import i18n from "@/i18n";
import {
	AUDIT_RESOURCES,
	type AuditEntry,
	type AuditFilter,
	type AuditOutcome,
	auditLogKey,
	exportAuditLog,
	listAuditLog,
} from "@/lib/audit-api";
import { notifyError } from "@/lib/notify";
import { cn } from "@/lib/utils";

const OUTCOMES: AuditOutcome[] = ["success", "denied", "failed"];

const OUTCOME_STYLE: Record<AuditOutcome, string> = {
	success: "bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
	denied: "bg-amber-500/10 text-amber-700 dark:text-amber-400",
	failed: "bg-destructive/10 text-destructive",
};

function when(iso: string): string {
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return "";
	return new Intl.DateTimeFormat(i18n.language, {
		dateStyle: "medium",
		timeStyle: "medium",
	}).format(d);
}

function EntryRows({ e }: { e: AuditEntry }) {
	const { t } = useTranslation("admin");
	const [open, setOpen] = useState(false);
	const Chevron = open ? ChevronDown : ChevronRight;
	return (
		<Fragment>
			<tr className="border-t align-top">
				<td className="py-2 pr-2">
					<button
						type="button"
						aria-expanded={open}
						aria-label={t("settings.audit.details")}
						onClick={() => setOpen((v) => !v)}
						className="rounded p-0.5 text-muted-foreground hover:bg-muted hover:text-foreground"
					>
						<Chevron className="size-4" />
					</button>
				</td>
				<td className="py-2 pr-3 whitespace-nowrap tabular-nums">
					{when(e.occurred_at)}
				</td>
				<td className="px-3 py-2">
					{e.actor_name ||
						e.actor_account_id ||
						t("settings.audit.unknownActor")}
				</td>
				<td className="px-3 py-2 font-mono text-xs">{e.action}</td>
				<td className="px-3 py-2">
					<span
						className={cn(
							"inline-block rounded-full px-2 py-0.5 text-xs font-medium",
							OUTCOME_STYLE[e.outcome],
						)}
					>
						{t(`settings.audit.outcomes.${e.outcome}`)}
					</span>
				</td>
			</tr>
			{open ? (
				<tr className="bg-muted/40">
					<td />
					<td colSpan={4} className="px-0 py-3 pr-3">
						<dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-xs">
							<dt className="text-muted-foreground">
								{t("settings.audit.fields.target")}
							</dt>
							<dd className="font-mono break-all">{e.target_id || "—"}</dd>
							<dt className="text-muted-foreground">
								{t("settings.audit.fields.request")}
							</dt>
							<dd className="font-mono break-all">
								{e.http_method} {e.route} → {e.status}
							</dd>
							<dt className="text-muted-foreground">
								{t("settings.audit.fields.signedInWith")}
							</dt>
							<dd>
								{e.actor_kind} · {e.auth_method}
							</dd>
							<dt className="text-muted-foreground">
								{t("settings.audit.fields.ip")}
							</dt>
							<dd className="font-mono">{e.ip || "—"}</dd>
							<dt className="text-muted-foreground">
								{t("settings.audit.fields.requestId")}
							</dt>
							<dd className="font-mono break-all">{e.request_id || "—"}</dd>
						</dl>
						{e.request !== null && e.request !== undefined ? (
							<pre className="mt-2 max-h-64 overflow-auto rounded-md border bg-background p-2 text-xs">
								{JSON.stringify(e.request, null, 2)}
							</pre>
						) : null}
					</td>
				</tr>
			) : null}
		</Fragment>
	);
}

/**
 * The administrative audit log: every attempt to change users, roles,
 * settings, sign-in policy or plugins, newest first, with filters and a CSV
 * export. Read-only by design; the server refuses edits to the log itself.
 */
export function AuditLogSettings() {
	const { t } = useTranslation("admin");
	const [filter, setFilter] = useState<AuditFilter>({});

	const query = useInfiniteQuery({
		queryKey: auditLogKey(filter),
		queryFn: ({ pageParam }) => listAuditLog(filter, pageParam),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (last) => last.next_cursor ?? undefined,
	});
	const entries = query.data?.pages.flatMap((p) => p.items) ?? [];

	const exportMutation = useMutation({
		mutationFn: () => exportAuditLog(filter),
		onSuccess: (blob) => {
			const url = URL.createObjectURL(blob);
			const a = document.createElement("a");
			a.href = url;
			a.download = "audit-log.csv";
			a.click();
			URL.revokeObjectURL(url);
			// The export is itself an audited action: show it.
			void query.refetch();
		},
		onError: (err) => notifyError(err, t("settings.audit.exportFailed")),
	});

	const set = (patch: Partial<AuditFilter>) =>
		setFilter((f) => ({ ...f, ...patch }));

	return (
		<Card>
			<CardHeader>
				<div className="flex flex-wrap items-start justify-between gap-3">
					<div className="min-w-0">
						<CardTitle>{t("settings.audit.title")}</CardTitle>
						<CardDescription>{t("settings.audit.description")}</CardDescription>
					</div>
					<Button
						variant="outline"
						size="sm"
						className="gap-1.5"
						disabled={exportMutation.isPending}
						onClick={() => exportMutation.mutate()}
					>
						<Download className="size-3.5" />
						{t("settings.audit.export")}
					</Button>
				</div>
			</CardHeader>
			<CardContent className="flex flex-col gap-4">
				<div className="flex flex-wrap items-end gap-3">
					<div className="flex flex-col gap-1">
						<Label htmlFor="audit-resource">
							{t("settings.audit.filters.area")}
						</Label>
						<NativeSelect
							id="audit-resource"
							value={filter.resource ?? ""}
							onChange={(ev) => set({ resource: ev.target.value || undefined })}
						>
							<NativeSelectOption value="">
								{t("settings.audit.filters.all")}
							</NativeSelectOption>
							{AUDIT_RESOURCES.map((r) => (
								<NativeSelectOption key={r} value={r}>
									{t(`settings.audit.areas.${r}`)}
								</NativeSelectOption>
							))}
						</NativeSelect>
					</div>
					<div className="flex flex-col gap-1">
						<Label htmlFor="audit-outcome">
							{t("settings.audit.filters.outcome")}
						</Label>
						<NativeSelect
							id="audit-outcome"
							value={filter.outcome ?? ""}
							onChange={(ev) =>
								set({
									outcome: (ev.target.value || undefined) as
										| AuditOutcome
										| undefined,
								})
							}
						>
							<NativeSelectOption value="">
								{t("settings.audit.filters.all")}
							</NativeSelectOption>
							{OUTCOMES.map((o) => (
								<NativeSelectOption key={o} value={o}>
									{t(`settings.audit.outcomes.${o}`)}
								</NativeSelectOption>
							))}
						</NativeSelect>
					</div>
					<div className="flex flex-col gap-1">
						<Label htmlFor="audit-from">
							{t("settings.audit.filters.from")}
						</Label>
						<Input
							id="audit-from"
							type="date"
							className="h-8 w-40"
							value={filter.fromDay ?? ""}
							onChange={(ev) => set({ fromDay: ev.target.value || undefined })}
						/>
					</div>
					<div className="flex flex-col gap-1">
						<Label htmlFor="audit-to">{t("settings.audit.filters.to")}</Label>
						<Input
							id="audit-to"
							type="date"
							className="h-8 w-40"
							value={filter.toDay ?? ""}
							onChange={(ev) => set({ toDay: ev.target.value || undefined })}
						/>
					</div>
				</div>

				{query.isError ? (
					<InlineNotice tone="error">
						{t("settings.audit.loadFailed")}
					</InlineNotice>
				) : query.isLoading ? (
					<div className="flex flex-col gap-2">
						<Skeleton className="h-8 w-full" />
						<Skeleton className="h-8 w-full" />
						<Skeleton className="h-8 w-full" />
					</div>
				) : entries.length === 0 ? (
					<p className="py-6 text-center text-sm text-muted-foreground">
						{t("settings.audit.empty")}
					</p>
				) : (
					<div className="overflow-x-auto">
						<table className="w-full min-w-[640px] text-sm">
							<thead>
								<tr className="text-left text-xs text-muted-foreground">
									<th className="w-6" />
									<th scope="col" className="py-2 pr-3 font-medium">
										{t("settings.audit.columns.when")}
									</th>
									<th scope="col" className="px-3 py-2 font-medium">
										{t("settings.audit.columns.who")}
									</th>
									<th scope="col" className="px-3 py-2 font-medium">
										{t("settings.audit.columns.action")}
									</th>
									<th scope="col" className="px-3 py-2 font-medium">
										{t("settings.audit.columns.outcome")}
									</th>
								</tr>
							</thead>
							<tbody>
								{entries.map((e) => (
									<EntryRows key={e.id} e={e} />
								))}
							</tbody>
						</table>
					</div>
				)}

				{query.hasNextPage ? (
					<Button
						variant="outline"
						size="sm"
						className="self-center"
						disabled={query.isFetchingNextPage}
						onClick={() => void query.fetchNextPage()}
					>
						{t("settings.audit.loadMore")}
					</Button>
				) : null}
			</CardContent>
		</Card>
	);
}
