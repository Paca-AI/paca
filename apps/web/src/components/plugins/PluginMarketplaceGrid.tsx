import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Download, KeyRound, Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
	type MarketplacePlugin,
	marketplacePluginsQueryOptions,
	pluginsQueryOptions,
} from "@/lib/plugin-api";
import { PluginApprovalDialog } from "./PluginApprovalDialog";
import { LegacyBadge, LegacyNotice, PluginAvatar } from "./PluginIdentity";
import { describeCapabilities } from "./plugin-display";
import { usePluginActions } from "./use-plugin-actions";

function matchesQuery(plugin: MarketplacePlugin, query: string): boolean {
	const q = query.toLowerCase();
	return [plugin.name, plugin.display_name, plugin.description].some((text) =>
		text.toLowerCase().includes(q),
	);
}

/** The marketplace catalog: find a plugin, install it or open its page. */
export function PluginMarketplaceGrid() {
	const { t } = useTranslation("plugins");
	const [query, setQuery] = useState("");
	const { data: marketplace = [], isLoading } = useQuery(
		marketplacePluginsQueryOptions,
	);
	const { data: installed = [] } = useQuery(pluginsQueryOptions);
	const actions = usePluginActions();

	const filtered = marketplace.filter((plugin) => matchesQuery(plugin, query));

	if (isLoading) {
		return (
			<div className="py-6 text-sm text-muted-foreground">
				{t("marketplace.loading")}
			</div>
		);
	}

	return (
		<div className="space-y-4">
			<div className="relative max-w-sm">
				<Search className="absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
				<Input
					value={query}
					onChange={(e) => setQuery(e.target.value)}
					placeholder={t("marketplace.searchPlaceholder")}
					className="pl-9"
				/>
			</div>

			{filtered.length === 0 ? (
				<div className="py-6 text-sm text-muted-foreground">
					{t("marketplace.empty")}
				</div>
			) : (
				<ul className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
					{filtered.map((plugin) => {
						const current = installed.find((p) => p.name === plugin.name);
						const error = actions.errors.get(plugin.name);
						const installing = actions.busy.get(plugin.name) === "install";
						return (
							<li
								key={plugin.name}
								className="flex flex-col gap-3 rounded-xl border border-border/60 bg-card p-5 transition-colors hover:border-primary/40"
							>
								<div className="flex items-start gap-3">
									<PluginAvatar
										name={plugin.name}
										displayName={plugin.display_name}
										avatarUrl={plugin.avatar_url}
									/>
									<div className="min-w-0 flex-1">
										<Link
											to="/admin/plugins/$pluginId"
											params={{ pluginId: plugin.name }}
											className="block truncate text-sm font-medium text-foreground hover:underline"
										>
											{plugin.display_name}
										</Link>
										<p className="text-xs text-muted-foreground">
											{plugin.version}
										</p>
									</div>
									{current ? (
										<Badge variant="secondary" className="text-xs">
											{t("marketplace.card.installed")}
										</Badge>
									) : null}
								</div>

								<p className="line-clamp-2 flex-1 text-xs leading-5 text-muted-foreground">
									{plugin.description}
								</p>

								{current?.legacy_permissions ? <LegacyNotice /> : null}

								{!current && plugin.requested_config_keys?.length ? (
									<p className="flex items-start gap-1.5 text-xs text-muted-foreground">
										<KeyRound className="mt-0.5 size-3.5 shrink-0" />
										{t("marketplace.card.permissions.requests", {
											keys: describeCapabilities(
												plugin.requested_config_keys,
												t,
											),
										})}
									</p>
								) : null}

								{!current ? (
									<Button
										size="sm"
										className="self-start"
										disabled={installing}
										onClick={() => actions.install(plugin)}
									>
										<Download className="size-4" />
										{installing
											? t("marketplace.card.installing")
											: t("marketplace.card.install")}
									</Button>
								) : current.legacy_permissions ? (
									<span className="self-start">
										<LegacyBadge />
									</span>
								) : null}

								{error ? (
									<p className="text-xs text-destructive">{error}</p>
								) : null}
							</li>
						);
					})}
				</ul>
			)}

			<PluginApprovalDialog
				approval={actions.approval}
				onClose={actions.closeApproval}
			/>
		</div>
	);
}
