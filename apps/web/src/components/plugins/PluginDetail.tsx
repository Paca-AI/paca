import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { TFunction } from "i18next";
import {
	ArrowLeft,
	ArrowUpCircle,
	Download,
	ExternalLink,
	Info,
	Settings,
	ShieldCheck,
	Trash2,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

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
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
	type MarketplacePlugin,
	marketplacePluginsQueryOptions,
	type Plugin,
	pluginOutboundHostsQueryOptions,
	pluginsQueryOptions,
} from "@/lib/plugin-api";
import { PluginAccess } from "./PluginAccess";
import { PluginApprovalDialog } from "./PluginApprovalDialog";
import { LegacyBadge, LegacyNotice, PluginAvatar } from "./PluginIdentity";
import { PluginSection } from "./PluginSection";
import { PluginSettingsTab } from "./PluginSettingsTab";
import { describeCapabilities, hasUpdate } from "./plugin-display";
import { usePluginActions } from "./use-plugin-actions";

/** The parts a plugin ships, from the catalog or else its manifest. */
function parts(
	entry: MarketplacePlugin | undefined,
	plugin: Plugin | undefined,
) {
	const a = entry?.artifacts;
	const m = plugin?.manifest;
	return (
		[
			["backend", a ? !!a.backend_tar_gz_url : !!m?.backend],
			["frontend", a ? !!a.frontend_tar_gz_url : !!m?.frontend],
			["migrations", !!a?.migrations_tar_gz_url],
			["mcp", a ? !!a.mcp_tar_gz_url : !!m?.mcp],
			["skills", a ? !!a.skills_tar_gz_url : !!m?.skills],
		] as const
	).flatMap(([name, present]) => (present ? [name] : []));
}

/** A tab drawn like an item of the Settings page's side navigation. */
const NAV_ITEM =
	"h-auto flex-none justify-start max-md:w-auto! gap-2 rounded-md px-3 py-2 text-muted-foreground hover:bg-muted data-active:bg-muted data-active:text-foreground data-active:shadow-none! dark:data-active:border-transparent";

const PLACES: Record<string, string> = {
	"task.detail.section": "manage.places.taskDetail",
	"project.settings.tab": "manage.places.projectSettings",
	"project.page": "manage.places.projectPage",
	"admin.page": "manage.places.adminPage",
	"user.settings.tab": "manage.places.userSettings",
	"sidebar.general.section": "manage.places.sidebar",
	"sidebar.project.section": "manage.places.sidebar",
	view: "manage.places.view",
};

/** What an installed plugin adds to Paca, as sentences. */
function additions(plugin: Plugin, t: TFunction<"plugins">): string[] {
	const { capabilities, customPermissions, frontend } = plugin.manifest;
	const out: string[] = [];
	if (capabilities?.includes("git-provider")) out.push(t("manage.addsGit"));
	const places = new Set(
		(frontend?.extensionPoints ?? []).flatMap((e) =>
			PLACES[e.point] ? [t(PLACES[e.point] as "manage.places.view")] : [],
		),
	);
	if (places.size > 0) {
		out.push(t("manage.addsPlaces", { places: [...places].join(", ") }));
	}
	if (customPermissions?.length) {
		out.push(
			t("manage.addsPermissions", {
				names: customPermissions.map((p) => p.label).join(", "),
			}),
		);
	}
	return out;
}

/** One plugin's page: what it is, how it is set up and what it may do. */
export function PluginDetail({
	name,
	onRemoved,
}: {
	/** The plugin's name (its manifest id). */
	name: string;
	/** Called after uninstalling a plugin the catalog cannot show any more. */
	onRemoved: () => void;
}) {
	const { t } = useTranslation("plugins");
	const installedQuery = useQuery(pluginsQueryOptions);
	const marketplaceQuery = useQuery(marketplacePluginsQueryOptions);
	const { data: hosts = [], isLoading: hostsLoading } = useQuery(
		pluginOutboundHostsQueryOptions,
	);
	const actions = usePluginActions();
	const [confirming, setConfirming] = useState(false);

	const plugin = installedQuery.data?.find((p) => p.name === name);
	const entry = marketplaceQuery.data?.find((m) => m.name === name);

	const back = (
		<Link
			to="/admin/plugins"
			className="inline-flex w-fit items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
		>
			<ArrowLeft className="size-4" />
			{t("manage.back")}
		</Link>
	);

	if (!plugin && !entry) {
		if (installedQuery.isLoading || marketplaceQuery.isLoading) return null;
		return (
			<div className="space-y-4">
				{back}
				<p className="text-sm text-muted-foreground">{t("manage.notFound")}</p>
			</div>
		);
	}

	const displayName =
		entry?.display_name ?? plugin?.manifest.displayName ?? name;
	const description = entry?.description ?? plugin?.manifest.description;
	const busy = actions.busy.get(name);
	const error = actions.errors.get(name);
	const update =
		plugin && entry && hasUpdate(entry.version, plugin.version)
			? entry.version
			: undefined;
	const waiting =
		hosts.filter((h) => h.plugin_id === plugin?.id && h.status === "pending")
			.length + (plugin?.pending_config_keys?.length ? 1 : 0);
	const added = plugin ? additions(plugin, t) : [];

	const overview = (
		<div className="flex flex-col gap-4">
			<PluginSection title={t("manage.about")}>
				<div className="space-y-4">
					{description && (
						<p className="max-w-prose whitespace-pre-wrap text-sm leading-6">
							{description}
						</p>
					)}
					<div className="flex flex-wrap gap-1.5">
						{parts(entry, plugin).map((part) => (
							<Badge key={part} variant="secondary" className="text-xs">
								{t(`marketplace.card.features.${part}`)}
							</Badge>
						))}
					</div>
					{!plugin && entry?.requested_config_keys?.length ? (
						<p className="text-sm text-muted-foreground">
							{t("marketplace.card.permissions.requests", {
								keys: describeCapabilities(entry.requested_config_keys, t),
							})}
						</p>
					) : null}
				</div>
			</PluginSection>
			{added.length > 0 && (
				<PluginSection title={t("manage.adds")}>
					<ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
						{added.map((line) => (
							<li key={line}>{line}</li>
						))}
					</ul>
				</PluginSection>
			)}
		</div>
	);

	return (
		<div className="flex flex-col gap-6">
			{back}
			<div className="flex flex-wrap items-center gap-3">
				<PluginAvatar
					name={name}
					displayName={displayName}
					avatarUrl={entry?.avatar_url}
					size="xl"
				/>
				<div className="min-w-48 flex-1">
					<div className="flex flex-wrap items-center gap-2">
						<h1 className="text-xl font-semibold tracking-tight">
							{displayName}
						</h1>
						{plugin?.legacy_permissions ? <LegacyBadge /> : null}
					</div>
					<p className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
						<span>{plugin?.version ?? entry?.version}</span>
						<span>{name}</span>
						{entry?.repository_url && (
							<a
								href={entry.repository_url}
								target="_blank"
								rel="noreferrer"
								className="inline-flex items-center gap-1 hover:text-foreground"
							>
								<ExternalLink className="size-3" />
								{t("marketplace.card.source")}
							</a>
						)}
					</p>
				</div>
				{plugin ? (
					<div className="flex items-center gap-2">
						<div className="flex items-center gap-2 text-sm">
							<Switch
								checked={plugin.enabled}
								disabled={!!busy}
								aria-label={t("manage.enabled")}
								onCheckedChange={(on) => actions.setEnabled(plugin.id, on)}
							/>
							{plugin.enabled ? t("manage.enabled") : t("manage.disabled")}
						</div>
						{update && (
							<Button
								size="sm"
								variant="secondary"
								disabled={!!busy}
								onClick={() => actions.upgrade(plugin.id)}
							>
								<ArrowUpCircle className="size-4" />
								{busy === "upgrade"
									? t("marketplace.card.upgrading")
									: t("marketplace.card.upgradeTo", { version: update })}
							</Button>
						)}
						<Button
							size="sm"
							variant="destructive"
							disabled={!!busy}
							onClick={() => setConfirming(true)}
						>
							<Trash2 className="size-4" />
							{busy === "uninstall"
								? t("marketplace.card.uninstalling")
								: t("marketplace.card.uninstall")}
						</Button>
					</div>
				) : (
					entry && (
						<Button
							size="sm"
							disabled={!!busy}
							onClick={() => actions.install(entry)}
						>
							<Download className="size-4" />
							{busy === "install"
								? t("marketplace.card.installing")
								: t("marketplace.card.install")}
						</Button>
					)
				)}
			</div>

			{error && (
				<p role="alert" className="text-sm text-destructive">
					{error}
				</p>
			)}
			{plugin?.legacy_permissions ? <LegacyNotice /> : null}

			{plugin && hostsLoading ? null : plugin ? (
				<Tabs
					defaultValue={waiting > 0 ? "access" : "overview"}
					orientation="vertical"
					className="flex-col gap-6 md:flex-row md:items-start"
				>
					<TabsList className="w-full flex-row! justify-start gap-1 overflow-x-auto bg-transparent p-0 md:w-52 md:shrink-0 md:flex-col!">
						<TabsTrigger value="overview" className={NAV_ITEM}>
							<Info />
							{t("manage.tabOverview")}
						</TabsTrigger>
						<TabsTrigger value="settings" className={NAV_ITEM}>
							<Settings />
							{t("manage.tabSettings")}
						</TabsTrigger>
						<TabsTrigger value="access" className={NAV_ITEM}>
							<ShieldCheck />
							{t("manage.tabAccess")}
							{waiting > 0 && (
								<Badge className="ml-auto bg-warning/10 text-warning">
									{waiting}
								</Badge>
							)}
						</TabsTrigger>
					</TabsList>
					<TabsContent value="overview" className="min-w-0">
						{overview}
					</TabsContent>
					<TabsContent value="settings" className="min-w-0">
						<PluginSettingsTab plugin={plugin} />
					</TabsContent>
					<TabsContent value="access" className="min-w-0">
						<PluginAccess
							plugin={plugin}
							approving={busy === "approve"}
							onApprove={(keys) => actions.askToApprove(plugin.id, keys)}
						/>
					</TabsContent>
				</Tabs>
			) : (
				overview
			)}

			<AlertDialog open={confirming} onOpenChange={setConfirming}>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle>
							{t("manage.uninstallTitle", { plugin: displayName })}
						</AlertDialogTitle>
						<AlertDialogDescription>
							{t("manage.uninstallDescription")}
						</AlertDialogDescription>
					</AlertDialogHeader>
					<AlertDialogFooter>
						<AlertDialogCancel>
							{t("marketplace.card.permissions.cancel")}
						</AlertDialogCancel>
						<AlertDialogAction
							onClick={async () => {
								setConfirming(false);
								if (!plugin) return;
								try {
									await actions.uninstall(plugin.id);
									if (!entry) onRemoved();
								} catch {
									// Shown above, from actions.errors.
								}
							}}
						>
							{t("marketplace.card.uninstall")}
						</AlertDialogAction>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>

			<PluginApprovalDialog
				approval={actions.approval}
				onClose={actions.closeApproval}
			/>
		</div>
	);
}
