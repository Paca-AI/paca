import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import {
	approvePluginConfigKeys,
	installMarketplacePlugin,
	type MarketplacePlugin,
	pluginsQueryOptions,
	setPluginEnabled,
	uninstallPlugin,
	upgradePlugin,
} from "@/lib/plugin-api";
import {
	keysNeedingApproval,
	resolveMutationErrorMessage,
} from "./plugin-display";

/** What the administrator is being asked to approve, and what to do then. */
export interface ApprovalRequest {
	pluginName: string;
	keys: string[];
	approve: () => void;
}

/**
 * Installing, updating, enabling, approving and removing plugins, shared by the
 * marketplace and a plugin's own page. Errors and in-progress state are kept by
 * plugin name, so each card shows only its own.
 */
export function usePluginActions() {
	const { t } = useTranslation("plugins");
	const qc = useQueryClient();
	const { data: installed = [] } = useQuery(pluginsQueryOptions);

	const [errors, setErrors] = useState<ReadonlyMap<string, string>>(new Map());
	const [busy, setBusy] = useState<ReadonlyMap<string, string>>(new Map());
	const [approval, setApproval] = useState<ApprovalRequest | null>(null);

	const nameOf = (pluginId: string) =>
		installed.find((p) => p.id === pluginId)?.name ?? pluginId;

	const start = (name: string, action: string) => {
		setBusy((prev) => new Map(prev).set(name, action));
		setErrors((prev) => {
			const next = new Map(prev);
			next.delete(name);
			return next;
		});
	};
	const finish = (name: string) =>
		setBusy((prev) => {
			const next = new Map(prev);
			next.delete(name);
			return next;
		});
	const fail = (name: string, err: unknown) =>
		setErrors((prev) =>
			new Map(prev).set(name, resolveMutationErrorMessage(err, t)),
		);
	const refresh = () => qc.invalidateQueries({ queryKey: ["plugins"] });

	const install = useMutation({
		mutationFn: installMarketplacePlugin,
		onMutate: ({ name }) => start(name, "install"),
		onSettled: (_data, _error, { name }) => finish(name),
		onSuccess: refresh,
		onError: (err, variables) => {
			// The catalog may not list what the downloaded plugin asks for.
			const keys = keysNeedingApproval(err);
			if (!keys.length) return fail(variables.name, err);
			setApproval({
				pluginName: variables.name,
				keys,
				approve: () =>
					install.mutate({
						...variables,
						approved_config_keys: [
							...(variables.approved_config_keys ?? []),
							...keys,
						],
					}),
			});
		},
	});

	const upgrade = useMutation({
		mutationFn: upgradePlugin,
		onMutate: ({ pluginId }) => start(nameOf(pluginId), "upgrade"),
		onSettled: (_data, _error, { pluginId }) => finish(nameOf(pluginId)),
		onSuccess: refresh,
		onError: (err, variables) => {
			const name = nameOf(variables.pluginId);
			const keys = keysNeedingApproval(err);
			if (!keys.length) return fail(name, err);
			setApproval({
				pluginName: name,
				keys,
				approve: () =>
					upgrade.mutate({
						...variables,
						approved_config_keys: [
							...(variables.approved_config_keys ?? []),
							...keys,
						],
					}),
			});
		},
	});

	const approve = useMutation({
		mutationFn: approvePluginConfigKeys,
		onMutate: ({ pluginId }) => start(nameOf(pluginId), "approve"),
		onSettled: (_data, _error, { pluginId }) => finish(nameOf(pluginId)),
		onSuccess: refresh,
		onError: (err, { pluginId }) => fail(nameOf(pluginId), err),
	});

	const enable = useMutation({
		mutationFn: setPluginEnabled,
		onMutate: ({ pluginId }) => start(nameOf(pluginId), "enable"),
		onSettled: (_data, _error, { pluginId }) => finish(nameOf(pluginId)),
		onSuccess: refresh,
		onError: (err, { pluginId }) => fail(nameOf(pluginId), err),
	});

	const uninstall = useMutation({
		mutationFn: uninstallPlugin,
		onMutate: (pluginId) => start(nameOf(pluginId), "uninstall"),
		onSettled: (_data, _error, pluginId) => finish(nameOf(pluginId)),
		onSuccess: refresh,
		onError: (err, pluginId) => fail(nameOf(pluginId), err),
	});

	return {
		errors,
		busy,
		approval,
		closeApproval: () => setApproval(null),
		/** Installs, asking first when the catalog lists privileged permissions. */
		install: (plugin: MarketplacePlugin) => {
			const request = { name: plugin.name, enabled: true };
			const keys = plugin.requested_config_keys;
			if (!keys?.length) {
				install.mutate(request);
				return;
			}
			setApproval({
				pluginName: plugin.name,
				keys,
				approve: () =>
					install.mutate({ ...request, approved_config_keys: keys }),
			});
		},
		upgrade: (pluginId: string) => upgrade.mutate({ pluginId }),
		askToApprove: (pluginId: string, keys: string[]) =>
			setApproval({
				pluginName: nameOf(pluginId),
				keys,
				approve: () => approve.mutate({ pluginId, approved_config_keys: keys }),
			}),
		setEnabled: (pluginId: string, enabled: boolean) =>
			enable.mutate({ pluginId, enabled }),
		uninstall: uninstall.mutateAsync,
	};
}
