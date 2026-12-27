import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
	ArrowUpCircle,
	ChevronRight,
	Puzzle,
	Search,
	TriangleAlert,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { OptionSelect } from "@/components/ui/option-select";
import { Separator } from "@/components/ui/separator";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "@/components/ui/table";
import {
	marketplacePluginsQueryOptions,
	pluginOutboundHostsQueryOptions,
	pluginsQueryOptions,
} from "@/lib/plugin-api";
import { LegacyBadge, PluginAvatar } from "./PluginIdentity";
import { hasUpdate } from "./plugin-display";

const HEAD = "h-10 px-4 text-xs font-semibold tracking-wide uppercase sm:px-5";
const FILTERS = ["all", "enabled", "disabled", "attention"] as const;

/** The installed plugins, each with what needs the administrator's attention. */
export function PluginInstalledList({ onBrowse }: { onBrowse: () => void }) {
	const { t } = useTranslation("plugins");
	const { data: installed = [], isLoading } = useQuery(pluginsQueryOptions);
	// The list stands on its own: the catalog only adds avatars and updates.
	const { data: marketplace = [] } = useQuery(marketplacePluginsQueryOptions);
	const { data: hosts = [] } = useQuery(pluginOutboundHostsQueryOptions);
	const [query, setQuery] = useState("");
	const [filter, setFilter] = useState<string>("all");

	if (isLoading) return null;
	if (installed.length === 0) {
		return (
			<div className="flex flex-col items-center gap-3 rounded-xl border border-dashed py-12">
				<Puzzle className="size-6 text-muted-foreground" />
				<p className="text-sm text-muted-foreground">
					{t("manage.emptyInstalled")}
				</p>
				<Button size="sm" onClick={onBrowse}>
					{t("manage.browse")}
				</Button>
			</div>
		);
	}

	const rows = installed.map((plugin) => {
		const entry = marketplace.find((m) => m.name === plugin.name);
		const waiting = hosts.filter(
			(h) => h.plugin_id === plugin.id && h.status === "pending",
		).length;
		const needsApproval = !!plugin.pending_config_keys?.length;
		return {
			plugin,
			entry,
			waiting,
			needsApproval,
			displayName:
				entry?.display_name ?? plugin.manifest.displayName ?? plugin.name,
			update: !!entry && hasUpdate(entry.version, plugin.version),
			attention: needsApproval || waiting > 0 || !!plugin.legacy_permissions,
		};
	});
	const updates = rows.filter((r) => r.update).length;
	const attention = rows.filter((r) => r.attention).length;
	const q = query.trim().toLowerCase();
	const shown = rows.filter(
		(r) =>
			(r.displayName.toLowerCase().includes(q) ||
				r.plugin.name.toLowerCase().includes(q)) &&
			(filter === "all" ||
				(filter === "attention"
					? r.attention
					: r.plugin.enabled === (filter === "enabled"))),
	);

	return (
		<div className="flex flex-col gap-4">
			<div className="flex flex-wrap items-center gap-x-5 gap-y-2 rounded-xl border bg-muted/20 px-5 py-3 text-sm">
				<span className="flex items-center gap-2">
					<Puzzle className="size-4 text-primary" />
					{t("manage.statInstalled", { count: rows.length })}
				</span>
				{updates > 0 && (
					<>
						<Separator orientation="vertical" className="h-4" />
						<span className="flex items-center gap-2">
							<ArrowUpCircle className="size-4 text-primary" />
							{t("manage.statUpdates", { count: updates })}
						</span>
					</>
				)}
				{attention > 0 && (
					<>
						<Separator orientation="vertical" className="h-4" />
						<span className="flex items-center gap-2 text-warning">
							<TriangleAlert className="size-4" />
							{t("manage.statAttention", { count: attention })}
						</span>
					</>
				)}
			</div>

			<div className="flex flex-col gap-2 sm:flex-row">
				<div className="relative flex-1">
					<Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
					<Input
						type="search"
						value={query}
						onChange={(e) => setQuery(e.target.value)}
						placeholder={t("marketplace.searchPlaceholder")}
						aria-label={t("marketplace.searchPlaceholder")}
						className="pl-8"
					/>
				</div>
				<OptionSelect
					aria-label={t("manage.columnStatus")}
					className="w-full sm:w-48"
					value={filter}
					onValueChange={setFilter}
					options={FILTERS.map((value) => ({
						value,
						label: t(`manage.filter.${value}`),
					}))}
				/>
			</div>

			<div className="overflow-x-auto rounded-xl border">
				<Table>
					<TableHeader>
						<TableRow className="bg-muted/40 hover:bg-muted/40">
							<TableHead className={HEAD}>{t("manage.columnPlugin")}</TableHead>
							<TableHead className={`${HEAD} hidden w-28 md:table-cell`}>
								{t("manage.columnVersion")}
							</TableHead>
							<TableHead className={`${HEAD} w-40 sm:w-72`}>
								{t("manage.columnStatus")}
							</TableHead>
							<TableHead className="w-10" />
						</TableRow>
					</TableHeader>
					<TableBody>
						{shown.length === 0 && (
							<TableRow>
								<TableCell
									colSpan={4}
									className="py-8 text-center text-muted-foreground"
								>
									{t("manage.noMatch")}
								</TableCell>
							</TableRow>
						)}
						{shown.map(
							({
								plugin,
								entry,
								displayName,
								waiting,
								needsApproval,
								update,
							}) => (
								<TableRow key={plugin.id}>
									<TableCell className="px-4 sm:px-5">
										<Link
											to="/admin/plugins/$pluginId"
											params={{ pluginId: plugin.name }}
											className="group/name flex min-w-0 items-center gap-3"
										>
											<PluginAvatar
												name={plugin.name}
												displayName={displayName}
												avatarUrl={entry?.avatar_url}
											/>
											<span className="min-w-0">
												<span className="block truncate text-sm font-medium text-foreground group-hover/name:underline">
													{displayName}
												</span>
												<span className="block truncate font-mono text-xs text-muted-foreground">
													{plugin.name}
												</span>
											</span>
										</Link>
									</TableCell>
									<TableCell className="hidden px-4 text-muted-foreground tabular-nums sm:px-5 md:table-cell">
										{plugin.version}
									</TableCell>
									<TableCell className="px-4 sm:px-5">
										<div className="flex flex-wrap items-center gap-1.5">
											<Badge
												variant="secondary"
												className={
													plugin.enabled
														? "bg-primary/10 text-primary"
														: "text-muted-foreground"
												}
											>
												{plugin.enabled
													? t("manage.enabled")
													: t("manage.disabled")}
											</Badge>
											{needsApproval && (
												<Badge className="bg-warning/10 text-warning">
													{t("manage.needsApproval")}
												</Badge>
											)}
											{waiting > 0 && (
												<Badge className="bg-warning/10 text-warning">
													{t("manage.hostsToApprove", { count: waiting })}
												</Badge>
											)}
											{update && (
												<Badge variant="outline" className="gap-1">
													<ArrowUpCircle className="size-3" />
													{t("marketplace.card.updateAvailable")}
												</Badge>
											)}
											{plugin.legacy_permissions ? <LegacyBadge /> : null}
										</div>
									</TableCell>
									<TableCell className="pr-4">
										<ChevronRight className="size-4 text-muted-foreground" />
									</TableCell>
								</TableRow>
							),
						)}
					</TableBody>
				</Table>
			</div>
		</div>
	);
}
