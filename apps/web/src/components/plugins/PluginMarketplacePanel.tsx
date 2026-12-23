import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import {
	AlertTriangle,
	ArrowUpCircle,
	Database,
	Download,
	ExternalLink,
	KeyRound,
	LayoutTemplate,
	Search,
	Server,
	Trash2,
	Wand2,
	Zap,
} from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { EntityAvatar } from "@/components/shared/entity-avatar";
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
import { Input } from "@/components/ui/input";
import {
	ApiErrorCode,
	getApiErrorCode,
	getApiErrorDetails,
	getApiErrorMessage,
} from "@/lib/api-error";
import {
	approvePluginConfigKeys,
	installMarketplacePlugin,
	type MarketplacePlugin,
	marketplacePluginsQueryOptions,
	pluginsQueryOptions,
	uninstallPlugin,
	upgradePlugin,
} from "@/lib/plugin-api";
import { PACA_AVATAR_LIGHT } from "@/lib/provider-logos";

/** Plugins published under the com.paca namespace are first-party. */
function isOfficialPlugin(name: string): boolean {
	return name.startsWith("com.paca.");
}

/**
 * Resolves an install/upgrade mutation failure to a fully translated message
 * worth showing the admin. `PLUGIN_INCOMPATIBLE_HOST_VERSION` carries
 * request-specific detail (the required and running versions) as structured,
 * non-localized `error_details` — interpolated into a translated string here
 * rather than showing the server's English-only `error` text directly. Other
 * recognized codes get a plain friendly translated message; anything else
 * falls back to the raw server message, then a generic translated string.
 */
function resolveMutationErrorMessage(
	err: unknown,
	t: TFunction<"plugins">,
): string {
	const code = getApiErrorCode(err);

	if (code === ApiErrorCode.PluginIncompatibleHostVersion) {
		const details = getApiErrorDetails(err);
		if (details?.required_version && details?.host_version) {
			return t("marketplace.card.errors.incompatibleHostVersion", {
				required: details.required_version,
				current: details.host_version,
			});
		}
		return t("marketplace.card.errors.incompatibleHostVersionGeneric");
	}

	const knownMessages: Partial<Record<string, string>> = {
		[ApiErrorCode.PluginAlreadyUpToDate]: t(
			"marketplace.card.errors.alreadyUpToDate",
		),
		[ApiErrorCode.PluginDowngradeNotAllowed]: t(
			"marketplace.card.errors.downgradeNotAllowed",
		),
		[ApiErrorCode.PluginNotFound]: t("marketplace.card.errors.notFound"),
		[ApiErrorCode.PluginNameTaken]: t("marketplace.card.errors.nameTaken"),
	};
	return (
		(code && knownMessages[code]) ??
		getApiErrorMessage(err) ??
		t("marketplace.card.errors.generic")
	);
}

/** The keys an approval-required error asks for; empty for any other error. */
function keysNeedingApproval(err: unknown): string[] {
	if (getApiErrorCode(err) !== ApiErrorCode.PluginPermissionApprovalRequired) {
		return [];
	}
	return getApiErrorDetails(err)?.config_keys?.split(",") ?? [];
}

/** What the administrator is being asked to approve, and what to do then. */
interface ApprovalRequest {
	pluginName: string;
	keys: string[];
	approve: () => void;
}

function matchesQuery(plugin: MarketplacePlugin, query: string): boolean {
	if (!query) return true;
	const q = query.toLowerCase();
	return (
		plugin.name.toLowerCase().includes(q) ||
		plugin.display_name.toLowerCase().includes(q) ||
		plugin.description.toLowerCase().includes(q)
	);
}

/**
 * Returns >0 if a is newer, 0 if equal, <0 if a is older.
 * Only strict "X.Y.Z" (or "vX.Y.Z") versions are accepted.
 * Pre-release identifiers and build metadata cause an error.
 */
function compareSemver(a: string, b: string): number {
	const parse = (v: string): [number, number, number] => {
		v = v.replace(/^v/, "");
		// Reject build metadata
		if (v.includes("+")) {
			throw new Error(
				`Version "${v}" must not contain build metadata; only strict X.Y.Z versions are supported`,
			);
		}
		// Reject pre-release identifiers
		if (v.includes("-")) {
			throw new Error(
				`Version "${v}" must not contain pre-release identifiers; only strict X.Y.Z versions are supported`,
			);
		}
		const parts = v.split(".");
		if (parts.length !== 3) {
			throw new Error(`Expected major.minor.patch, got "${v}"`);
		}
		const nums = parts.map((p) => {
			const n = Number.parseInt(p, 10);
			if (Number.isNaN(n) || n < 0) {
				throw new Error(`Non-numeric version component "${p}" in "${v}"`);
			}
			return n;
		});
		return [nums[0], nums[1], nums[2]];
	};
	const pa = parse(a);
	const pb = parse(b);
	for (let i = 0; i < 3; i++) {
		const diff = pa[i] - pb[i];
		if (diff !== 0) return diff;
	}
	return 0;
}

interface FeatureBadgeProps {
	icon: React.ReactNode;
	label: string;
}

function FeatureBadge({ icon, label }: FeatureBadgeProps) {
	return (
		<Badge variant="secondary" className="gap-1.5 text-xs h-5">
			{icon}
			<span>{label}</span>
		</Badge>
	);
}

/** An installed plugin waiting for an administrator's approval. */
function PendingKeysNotice({
	pluginName,
	keys,
	disabled,
	errorMessage,
	onApprove,
}: {
	/** Set when the notice does not sit on the plugin's own card. */
	pluginName?: string;
	/** Why the last approval failed, when no card is there to say so. */
	errorMessage?: string;
	keys: string[];
	disabled: boolean;
	onApprove: () => void;
}) {
	const { t } = useTranslation("plugins");
	return (
		<div className="space-y-1">
			<div
				role="alert"
				className="flex items-center gap-2 rounded-md border border-warning/50 bg-warning/10 px-3 py-2 text-xs text-warning"
			>
				<KeyRound className="size-3.5 shrink-0" />
				<span className="flex-1">
					{pluginName ? <strong className="mr-1">{pluginName}</strong> : null}
					{t("marketplace.card.permissions.pending", { keys: keys.join(", ") })}
				</span>
				<Button
					size="sm"
					variant="outline"
					disabled={disabled}
					onClick={onApprove}
				>
					{t("marketplace.card.permissions.approve")}
				</Button>
			</div>
			{errorMessage ? (
				<p role="alert" className="text-xs text-destructive">
					{errorMessage}
				</p>
			) : null}
		</div>
	);
}

function PluginCard({
	plugin,
	isInstalled,
	isInstalling,
	isUninstalling,
	isUpgrading,
	installedVersion,
	legacyPermissions,
	errorMessage,
	pendingKeys,
	isApproving,
	onInstall,
	onUninstall,
	onUpgrade,
	onApprove,
}: {
	plugin: MarketplacePlugin;
	isInstalled: boolean;
	isInstalling: boolean;
	isUninstalling: boolean;
	isUpgrading: boolean;
	installedVersion?: string;
	/** The installed package still declares requirePermissions. */
	legacyPermissions?: boolean;
	errorMessage?: string;
	/** Keys the installed plugin asks for and nobody has approved. */
	pendingKeys?: string[];
	isApproving: boolean;
	onApprove: () => void;
	onInstall: (name: string) => void;
	onUninstall: (name: string) => void;
	onUpgrade: (pluginName: string) => void;
}) {
	const { t } = useTranslation("plugins");
	const { artifacts } = plugin;
	const hasBackend = !!artifacts.backend_tar_gz_url;
	const hasFrontend = !!artifacts.frontend_tar_gz_url;
	const hasMigrations = !!artifacts.migrations_tar_gz_url;
	const hasMCP = !!artifacts.mcp_tar_gz_url;
	const hasSkills = !!artifacts.skills_tar_gz_url;

	let upgradeAvailable = false;
	if (isInstalled && installedVersion) {
		try {
			upgradeAvailable = compareSemver(plugin.version, installedVersion) > 0;
		} catch (err) {
			// Invalid version format - treat as no upgrade available
			console.warn(
				`Invalid version format for plugin ${plugin.name}: marketplace=${plugin.version}, installed=${installedVersion}`,
				err,
			);
		}
	}

	return (
		<div className="rounded-lg border border-border/60 bg-card p-4 space-y-3 hover:border-border/80 transition-colors">
			<div className="flex items-start gap-3">
				<div className="relative shrink-0">
					<EntityAvatar
						name={plugin.display_name}
						avatarUrl={plugin.avatar_url}
						size="lg"
						shape="rounded"
					/>
					{isOfficialPlugin(plugin.name) ? (
						<img
							src={PACA_AVATAR_LIGHT}
							alt={t("marketplace.card.official")}
							title={t("marketplace.card.official")}
							data-testid="paca-plugin-badge"
							className="absolute -right-1 -bottom-1 size-4 rounded-full bg-white object-contain p-px ring-2 ring-white"
						/>
					) : null}
				</div>
				<div className="min-w-0 flex-1">
					<div className="flex items-center gap-2 flex-wrap">
						<p className="font-medium text-sm truncate">
							{plugin.display_name}
						</p>
						<Badge variant="outline" className="text-xs">
							{plugin.version}
						</Badge>
						{isInstalled ? (
							<Badge className="text-xs">
								{t("marketplace.card.installed")}
							</Badge>
						) : null}
						{upgradeAvailable ? (
							<Badge variant="secondary" className="text-xs gap-1">
								<ArrowUpCircle className="size-3" />
								{t("marketplace.card.updateAvailable")}
							</Badge>
						) : null}
						{isInstalled && legacyPermissions ? (
							<Badge
								variant="outline"
								className="text-xs gap-1 border-warning/60 text-warning"
							>
								<AlertTriangle className="size-3" />
								{t("marketplace.card.legacyPermissions.badge")}
							</Badge>
						) : null}
					</div>
					<p className="text-xs text-muted-foreground truncate">
						{plugin.name}
					</p>
				</div>
			</div>

			{isInstalled && legacyPermissions ? (
				<div
					role="alert"
					className="flex items-start gap-2 rounded-md border border-warning/50 bg-warning/10 px-3 py-2 text-xs text-warning"
				>
					<AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
					<span>{t("marketplace.card.legacyPermissions.description")}</span>
				</div>
			) : null}

			{pendingKeys?.length ? (
				<PendingKeysNotice
					keys={pendingKeys}
					disabled={isApproving}
					onApprove={onApprove}
				/>
			) : plugin.requested_config_keys?.length ? (
				<p className="flex items-center gap-1.5 text-xs text-muted-foreground">
					<KeyRound className="size-3.5 shrink-0" />
					{t("marketplace.card.permissions.requests", {
						keys: plugin.requested_config_keys.join(", "),
					})}
				</p>
			) : null}

			<div className="rounded-md bg-muted/40 px-3 py-2">
				<p className="text-xs whitespace-pre-wrap leading-5">
					{plugin.description}
				</p>
			</div>

			<div className="space-y-2">
				<div className="flex items-center gap-1.5 flex-wrap">
					{hasBackend && (
						<FeatureBadge
							icon={<Server className="size-3" />}
							label={t("marketplace.card.features.backend")}
						/>
					)}
					{hasFrontend && (
						<FeatureBadge
							icon={<LayoutTemplate className="size-3" />}
							label={t("marketplace.card.features.frontend")}
						/>
					)}
					{hasMigrations && (
						<FeatureBadge
							icon={<Database className="size-3" />}
							label={t("marketplace.card.features.migrations")}
						/>
					)}
					{hasMCP && (
						<FeatureBadge
							icon={<Zap className="size-3" />}
							label={t("marketplace.card.features.mcp")}
						/>
					)}
					{hasSkills && (
						<FeatureBadge
							icon={<Wand2 className="size-3" />}
							label={t("marketplace.card.features.skills")}
						/>
					)}
				</div>

				<div className="flex items-center justify-between gap-2">
					{plugin.repository_url ? (
						<a
							href={plugin.repository_url}
							target="_blank"
							rel="noreferrer"
							className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
						>
							<ExternalLink className="size-3.5" />
							{t("marketplace.card.source")}
						</a>
					) : (
						<span /> // Spacer for alignment
					)}
					{isInstalled ? (
						<div className="flex items-center gap-2">
							{upgradeAvailable ? (
								<Button
									size="sm"
									variant="secondary"
									disabled={isUpgrading || isUninstalling}
									onClick={() => onUpgrade(plugin.name)}
								>
									<ArrowUpCircle className="size-4" />
									{isUpgrading
										? t("marketplace.card.upgrading")
										: t("marketplace.card.upgradeTo", {
												version: plugin.version,
											})}
								</Button>
							) : null}
							<Button
								size="sm"
								variant="destructive"
								disabled={isUninstalling || isUpgrading}
								onClick={() => onUninstall(plugin.name)}
							>
								<Trash2 className="size-4" />
								{isUninstalling
									? t("marketplace.card.uninstalling")
									: t("marketplace.card.uninstall")}
							</Button>
						</div>
					) : (
						<Button
							size="sm"
							disabled={isInstalling}
							onClick={() => onInstall(plugin.name)}
						>
							<Download className="size-4" />
							{isInstalling
								? t("marketplace.card.installing")
								: t("marketplace.card.install")}
						</Button>
					)}
				</div>

				{errorMessage ? (
					<div className="flex items-start gap-2 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
						<AlertTriangle className="size-3.5 shrink-0 translate-y-0.5" />
						<span>{errorMessage}</span>
					</div>
				) : null}
			</div>
		</div>
	);
}

export function PluginMarketplacePanel() {
	const { t } = useTranslation("plugins");
	const qc = useQueryClient();
	const [query, setQuery] = useState("");

	const { data: marketplace = [], isLoading } = useQuery(
		marketplacePluginsQueryOptions,
	);
	const { data: installed = [] } = useQuery(pluginsQueryOptions);

	const installedByName = useMemo(() => {
		return new Map(installed.map((p) => [p.name, p]));
	}, [installed]);

	const filtered = useMemo(() => {
		return marketplace.filter((plugin) => matchesQuery(plugin, query));
	}, [marketplace, query]);

	const [installingNames, setInstallingNames] = useState<Set<string>>(
		new Set(),
	);
	const [uninstallingIds, setUninstallingIds] = useState<Set<string>>(
		new Set(),
	);
	const [upgradingIds, setUpgradingIds] = useState<Set<string>>(new Set());

	// Keyed by marketplace plugin name / installed plugin id respectively, so
	// each card shows only the error from its own most recent attempt.
	const [installErrors, setInstallErrors] = useState<Map<string, string>>(
		new Map(),
	);
	const [upgradeErrors, setUpgradeErrors] = useState<Map<string, string>>(
		new Map(),
	);

	const [approval, setApproval] = useState<ApprovalRequest | null>(null);

	const installMutation = useMutation({
		mutationFn: installMarketplacePlugin,
		onMutate: (variables) => {
			setInstallingNames((prev) => new Set(prev).add(variables.name));
			setInstallErrors((prev) => {
				if (!prev.has(variables.name)) return prev;
				const next = new Map(prev);
				next.delete(variables.name);
				return next;
			});
		},
		onSettled: (_data, _error, variables) => {
			setInstallingNames((prev) => {
				const next = new Set(prev);
				next.delete(variables.name);
				return next;
			});
		},
		onError: (err, variables) => {
			// The catalog may not list what the downloaded plugin asks for.
			const keys = keysNeedingApproval(err);
			if (keys.length) {
				setApproval({
					pluginName: variables.name,
					keys,
					approve: () =>
						installMutation.mutate({
							...variables,
							approved_config_keys: keys,
						}),
				});
				return;
			}
			const message = resolveMutationErrorMessage(err, t);
			setInstallErrors((prev) => new Map(prev).set(variables.name, message));
		},
		onSuccess: async () => {
			await Promise.all([
				qc.invalidateQueries({ queryKey: ["plugins"] }),
				qc.invalidateQueries({ queryKey: ["plugins", "marketplace"] }),
			]);
		},
	});

	const uninstallMutation = useMutation({
		mutationFn: uninstallPlugin,
		onMutate: (pluginId) => {
			setUninstallingIds((prev) => new Set(prev).add(pluginId));
		},
		onSettled: (_data, _error, pluginId) => {
			setUninstallingIds((prev) => {
				const next = new Set(prev);
				next.delete(pluginId);
				return next;
			});
		},
		onSuccess: async () => {
			await Promise.all([
				qc.invalidateQueries({ queryKey: ["plugins"] }),
				qc.invalidateQueries({ queryKey: ["plugins", "marketplace"] }),
			]);
		},
	});

	const upgradeMutation = useMutation({
		mutationFn: upgradePlugin,
		onMutate: ({ pluginId }) => {
			setUpgradingIds((prev) => new Set(prev).add(pluginId));
			setUpgradeErrors((prev) => {
				if (!prev.has(pluginId)) return prev;
				const next = new Map(prev);
				next.delete(pluginId);
				return next;
			});
		},
		onSettled: (_data, _error, { pluginId }) => {
			setUpgradingIds((prev) => {
				const next = new Set(prev);
				next.delete(pluginId);
				return next;
			});
		},
		onError: (err, variables) => {
			const { pluginId } = variables;
			const keys = keysNeedingApproval(err);
			if (keys.length) {
				setApproval({
					pluginName:
						installed.find((p) => p.id === pluginId)?.name ?? pluginId,
					keys,
					approve: () =>
						upgradeMutation.mutate({
							pluginId,
							approved_config_keys: keys,
						}),
				});
				return;
			}
			const message = resolveMutationErrorMessage(err, t);
			setUpgradeErrors((prev) => new Map(prev).set(pluginId, message));
		},
		onSuccess: async () => {
			await qc.invalidateQueries({ queryKey: ["plugins"] });
		},
	});

	const approveMutation = useMutation({
		mutationFn: approvePluginConfigKeys,
		onMutate: ({ pluginId }) => {
			setUpgradeErrors((prev) => {
				const next = new Map(prev);
				next.delete(pluginId);
				return next;
			});
		},
		onError: (err, { pluginId }) => {
			const message = resolveMutationErrorMessage(err, t);
			setUpgradeErrors((prev) => new Map(prev).set(pluginId, message));
		},
		onSuccess: async () => {
			await qc.invalidateQueries({ queryKey: ["plugins"] });
		},
	});

	const askToApprove = (pluginId: string, name: string, keys: string[]) =>
		setApproval({
			pluginName: name,
			keys,
			approve: () =>
				approveMutation.mutate({ pluginId, approved_config_keys: keys }),
		});

	// Plugins the catalog does not list have no card to be approved from.
	const unlisted = installed.filter(
		(p) =>
			p.pending_config_keys?.length &&
			!marketplace.some((m) => m.name === p.name),
	);

	if (isLoading) {
		return (
			<div className="text-sm text-muted-foreground py-6">
				{t("marketplace.loading")}
			</div>
		);
	}

	return (
		<div className="space-y-4">
			<div className="relative">
				<Search className="size-4 text-muted-foreground absolute left-3 top-1/2 -translate-y-1/2" />
				<Input
					value={query}
					onChange={(e) => setQuery(e.target.value)}
					placeholder={t("marketplace.searchPlaceholder")}
					className="pl-9"
				/>
			</div>

			{unlisted.map((p) => (
				<PendingKeysNotice
					key={p.id}
					pluginName={p.name}
					errorMessage={upgradeErrors.get(p.id)}
					keys={p.pending_config_keys ?? []}
					disabled={approveMutation.isPending}
					onApprove={() =>
						askToApprove(p.id, p.name, p.pending_config_keys ?? [])
					}
				/>
			))}

			{filtered.length === 0 ? (
				<div className="text-sm text-muted-foreground py-6">
					{t("marketplace.empty")}
				</div>
			) : (
				<div className="grid grid-cols-1 gap-3">
					{filtered.map((plugin) => {
						const pluginId = installedByName.get(plugin.name)?.id;
						return (
							<PluginCard
								key={plugin.name}
								plugin={plugin}
								isInstalled={installedByName.has(plugin.name)}
								installedVersion={installedByName.get(plugin.name)?.version}
								legacyPermissions={
									installedByName.get(plugin.name)?.legacy_permissions
								}
								isInstalling={installingNames.has(plugin.name)}
								isUninstalling={!!pluginId && uninstallingIds.has(pluginId)}
								isUpgrading={!!pluginId && upgradingIds.has(pluginId)}
								errorMessage={
									installErrors.get(plugin.name) ??
									(pluginId ? upgradeErrors.get(pluginId) : undefined)
								}
								pendingKeys={
									installedByName.get(plugin.name)?.pending_config_keys
								}
								isApproving={approveMutation.isPending}
								onApprove={() => {
									const keys = installedByName.get(
										plugin.name,
									)?.pending_config_keys;
									if (pluginId && keys) {
										askToApprove(pluginId, plugin.name, keys);
									}
								}}
								onInstall={(name) => {
									const install = { name, enabled: true };
									const keys = plugin.requested_config_keys;
									if (!keys?.length) {
										installMutation.mutate(install);
										return;
									}
									setApproval({
										pluginName: name,
										keys,
										approve: () =>
											installMutation.mutate({
												...install,
												approved_config_keys: keys,
											}),
									});
								}}
								onUninstall={() => {
									if (!pluginId) return;
									uninstallMutation.mutate(pluginId);
								}}
								onUpgrade={() => {
									if (!pluginId) return;
									upgradeMutation.mutate({ pluginId });
								}}
							/>
						);
					})}
				</div>
			)}

			<AlertDialog
				open={approval !== null}
				onOpenChange={(open) => !open && setApproval(null)}
			>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle>
							{t("marketplace.card.permissions.dialogTitle")}
						</AlertDialogTitle>
						<AlertDialogDescription>
							{t("marketplace.card.permissions.dialogDescription", {
								plugin: approval?.pluginName,
								keys: approval?.keys.join(", "),
							})}
						</AlertDialogDescription>
					</AlertDialogHeader>
					<AlertDialogFooter>
						<AlertDialogCancel>
							{t("marketplace.card.permissions.cancel")}
						</AlertDialogCancel>
						<AlertDialogAction
							onClick={() => {
								approval?.approve();
								setApproval(null);
							}}
						>
							{t("marketplace.card.permissions.confirm")}
						</AlertDialogAction>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</div>
	);
}
