import { useQuery } from "@tanstack/react-query";
import { useCallback } from "react";
import { useLocale } from "@/hooks/use-locale";
import {
	type PluginNodeType,
	type PluginNodeTypes,
	pluginNodeTypesQueryOptions,
} from "@/lib/automation-api";
import {
	type Plugin,
	pluginsQueryOptions,
	type Translations,
} from "@/lib/plugin-api";

/** Exact locale, then its base language (`pt-BR` -> `pt`), then `text`. */
function translate<T extends string | undefined>(
	text: T,
	translations: Translations | undefined,
	locale: string,
): T | string {
	return translations?.[locale] || translations?.[locale.split("-")[0]] || text;
}

function localizeLabel<T extends { label?: string; labels?: Translations }>(
	item: T,
	locale: string,
): T {
	return { ...item, label: translate(item.label, item.labels, locale) };
}

/** The plugins with every translatable manifest text in the given locale. */
export function localizePlugins(plugins: Plugin[], locale: string): Plugin[] {
	return plugins.map((plugin) => {
		const { frontend, customPermissions } = plugin.manifest;
		return {
			...plugin,
			manifest: {
				...plugin.manifest,
				frontend: frontend && {
					...frontend,
					extensionPoints: frontend.extensionPoints?.map((reg) =>
						localizeLabel(reg, locale),
					),
					navItems: frontend.navItems?.map((nav) => localizeLabel(nav, locale)),
				},
				customPermissions: customPermissions?.map((perm) => ({
					...localizeLabel(perm, locale),
					description: translate(perm.description, perm.descriptions, locale),
				})),
			},
		};
	});
}

/**
 * The installed plugins with their manifest texts in the app's language. Use
 * it instead of `pluginsQueryOptions` wherever such a text is shown: `select`
 * changes with the language, so the texts follow a switch without a refetch.
 */
export function useLocalizedPlugins() {
	const { locale } = useLocale();
	const select = useCallback(
		(plugins: Plugin[]) => localizePlugins(plugins, locale),
		[locale],
	);
	return useQuery({ ...pluginsQueryOptions, select });
}

/** Like `useLocalizedPlugins`, for the plugins' automation node types. */
export function useLocalizedPluginNodeTypes(projectId: string) {
	const { locale } = useLocale();
	const select = useCallback(
		(types: PluginNodeTypes): PluginNodeTypes => {
			const localize = (nodes: PluginNodeType[]) =>
				nodes.map((node) => localizeLabel(node, locale));
			return {
				triggers: localize(types.triggers),
				conditions: localize(types.conditions),
				actions: localize(types.actions),
			};
		},
		[locale],
	);
	return useQuery({ ...pluginNodeTypesQueryOptions(projectId), select });
}
