import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AlertCircle } from "lucide-react";
import { useTranslation } from "react-i18next";

import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { hasPermission } from "@/lib/permissions";
import type { Plugin, PluginNavRegistration } from "@/lib/plugin-api";
import { RemoteComponent } from "@/lib/plugins/loader";
import { usePluginBaseProps } from "@/lib/plugins/plugin-props";
import { usePluginRegistry } from "@/lib/plugins/registry";
import { PluginSection } from "./PluginSection";

function AdminPage({ item }: { item: PluginNavRegistration }) {
	const { t } = useTranslation("errors");
	const baseProps = usePluginBaseProps(item.registration);
	return (
		<RemoteComponent
			registration={item.registration}
			componentProps={baseProps}
			fallback={
				<div className="flex items-center gap-2 rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
					<AlertCircle className="size-3.5 shrink-0" />
					<span>
						{t("pluginLoadFailedPrefix")} <strong>{item.pluginName}</strong>{" "}
						{t("pluginLoadFailedSuffix")}
					</span>
				</div>
			}
		/>
	);
}

/** A plugin's own admin pages, or where else it is set up. */
export function PluginSettingsTab({ plugin }: { plugin: Plugin }) {
	const { t } = useTranslation("plugins");
	const { getNavItems } = usePluginRegistry();
	const { data: permissions = [] } = useQuery(myPermissionsQueryOptions);

	// Same rule as the page's own route: no requiredPermission means plugins:write.
	const pages = getNavItems("admin").filter(
		(item) =>
			item.pluginId === plugin.manifest.id &&
			hasPermission(permissions, item.requiredPermission ?? "plugins:write"),
	);
	const points = (plugin.manifest.frontend?.extensionPoints ?? []).map(
		(e) => e.point,
	);
	const git = plugin.manifest.capabilities?.includes("git-provider");
	const project = points.includes("project.settings.tab");
	const user = points.includes("user.settings.tab");

	if (!plugin.enabled) {
		return (
			<PluginSection>
				<p className="text-sm text-muted-foreground">
					{t("manage.settingsDisabled")}
				</p>
			</PluginSection>
		);
	}

	const none = !git && !project && !user && pages.length === 0;

	// A plugin's own page brings its layout, so only the notes are carded.
	return (
		<div className="flex flex-col gap-4">
			{(git || project || user || none) && (
				<PluginSection>
					<div className="space-y-3 text-sm">
						{git && <p>{t("manage.settingsGit")}</p>}
						{project && <p>{t("manage.settingsProject")}</p>}
						{user && (
							<p>
								{t("manage.settingsUser")}{" "}
								<Link
									to="/account/preferences"
									className="text-primary underline"
								>
									{t("manage.openPreferences")}
								</Link>
							</p>
						)}
						{none && (
							<p className="text-muted-foreground">
								{t("manage.settingsNone")}
							</p>
						)}
					</div>
				</PluginSection>
			)}
			{pages.map((page) => (
				// Written as a page of its own: drop its outer width and padding
				// so it lines up with the cards around it.
				<div key={page.slug} className="*:max-w-none! *:p-0!">
					<AdminPage item={page} />
				</div>
			))}
		</div>
	);
}
