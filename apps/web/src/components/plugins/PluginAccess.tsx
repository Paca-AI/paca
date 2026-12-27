import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
	approvePluginOutboundHost,
	type Plugin,
	type PluginOutboundHost,
	pluginOutboundHostsQueryOptions,
	removePluginOutboundHost,
} from "@/lib/plugin-api";
import { PluginSection } from "./PluginSection";
import { describeCapabilities, describeCapability } from "./plugin-display";

/** The hosts a plugin calls: the ones it lists, the ones it asks for and the
 *  ones an administrator added. */
function NetworkAccess({ plugin }: { plugin: Plugin }) {
	const { t } = useTranslation("plugins");
	const qc = useQueryClient();
	const { data: all = [] } = useQuery(pluginOutboundHostsQueryOptions);
	const hosts = all.filter((h) => h.plugin_id === plugin.id);
	const listed = plugin.manifest.backend?.allowedOutboundDomains ?? [];
	// "*" and "*.domain" entries do nothing until an administrator approves them.
	const unapproved = (entry: string) =>
		entry.trim().startsWith("*") &&
		!plugin.granted_config_keys?.includes(
			`outbound:${entry.trim().toLowerCase()}`,
		);
	const [host, setHost] = useState("");

	const refresh = () =>
		qc.invalidateQueries({
			queryKey: pluginOutboundHostsQueryOptions.queryKey,
		});
	const approve = useMutation({
		mutationFn: approvePluginOutboundHost,
		onSuccess: refresh,
	});
	const add = useMutation({
		mutationFn: approvePluginOutboundHost,
		onSuccess: () => {
			setHost("");
			return refresh();
		},
	});
	const remove = useMutation({
		mutationFn: removePluginOutboundHost,
		onSuccess: refresh,
	});
	const busy = approve.isPending || add.isPending || remove.isPending;

	const row = (entry: PluginOutboundHost) => {
		const pending = entry.status === "pending";
		const target = { pluginId: plugin.id, host: entry.host };
		return (
			<li key={entry.host} className="flex items-center gap-3 py-2">
				<div className="min-w-0 flex-1">
					<div className="flex items-center gap-2">
						<span className="truncate font-mono text-sm">{entry.host}</span>
						{pending && (
							<Badge variant="secondary">{t("outboundHosts.pending")}</Badge>
						)}
					</div>
					{entry.reason && (
						<p className="text-xs text-muted-foreground">
							{t("outboundHosts.reason", { reason: entry.reason })}
						</p>
					)}
				</div>
				{pending && (
					<Button
						size="sm"
						disabled={busy}
						aria-label={t("outboundHosts.approveLabel", { host: entry.host })}
						onClick={() => approve.mutate(target)}
					>
						{t("outboundHosts.approve")}
					</Button>
				)}
				<Button
					size="sm"
					variant="outline"
					disabled={busy}
					aria-label={t(
						pending ? "outboundHosts.rejectLabel" : "outboundHosts.removeLabel",
						{ host: entry.host },
					)}
					onClick={() => remove.mutate(target)}
				>
					{t(pending ? "outboundHosts.reject" : "outboundHosts.remove")}
				</Button>
			</li>
		);
	};

	return (
		<PluginSection
			title={t("manage.network")}
			description={t("outboundHosts.description")}
		>
			<div className="space-y-3">
				{hosts.length === 0 && listed.length === 0 ? (
					<p className="text-sm text-muted-foreground">{t("manage.noHosts")}</p>
				) : (
					<ul className="divide-y divide-border/60">
						{hosts.map(row)}
						{listed.map((name) => (
							<li
								key={`listed:${name}`}
								className="flex items-center gap-3 py-2"
							>
								<span className="min-w-0 flex-1 truncate font-mono text-sm">
									{name}
								</span>
								{unapproved(name) && (
									<Badge variant="secondary">
										{t("outboundHosts.pending")}
									</Badge>
								)}
								<span className="text-xs text-muted-foreground">
									{t("manage.fromPlugin")}
								</span>
							</li>
						))}
					</ul>
				)}
				{(approve.isError || remove.isError) && (
					<p role="alert" className="text-sm text-destructive">
						{t("outboundHosts.error")}
					</p>
				)}
				<form
					className="flex flex-wrap gap-2"
					onSubmit={(e) => {
						e.preventDefault();
						add.mutate({ pluginId: plugin.id, host: host.trim() });
					}}
				>
					<Input
						value={host}
						onChange={(e) => setHost(e.target.value)}
						placeholder="gitlab.example.com"
						aria-label={t("outboundHosts.hostLabel")}
						className="min-w-48 flex-1"
					/>
					<Button type="submit" disabled={busy || !host.trim()}>
						{t("outboundHosts.add")}
					</Button>
				</form>
				{add.isError && (
					<p role="alert" className="text-sm text-destructive">
						{t("outboundHosts.addError")}
					</p>
				)}
			</div>
		</PluginSection>
	);
}

export function PluginAccess({
	plugin,
	approving,
	onApprove,
}: {
	plugin: Plugin;
	approving: boolean;
	onApprove: (keys: string[]) => void;
}) {
	const { t } = useTranslation("plugins");
	const pending = plugin.pending_config_keys ?? [];
	const granted = plugin.granted_config_keys ?? [];
	const declared = plugin.manifest.permissions ?? [];

	return (
		<div className="flex flex-col gap-4">
			{pending.length > 0 && (
				<div
					role="alert"
					className="flex items-center gap-2 rounded-md border border-warning/50 bg-warning/10 px-3 py-2 text-xs text-warning"
				>
					<KeyRound className="size-3.5 shrink-0" />
					<span className="flex-1">
						{t("marketplace.card.permissions.pending", {
							keys: describeCapabilities(pending, t),
						})}
					</span>
					<Button
						size="sm"
						variant="outline"
						disabled={approving}
						onClick={() => onApprove(pending)}
					>
						{t("marketplace.card.permissions.approve")}
					</Button>
				</div>
			)}

			{plugin.manifest.backend && <NetworkAccess plugin={plugin} />}

			<PluginSection title={t("manage.permissions")}>
				<div className="space-y-2">
					{granted.length === 0 && declared.length === 0 && (
						<p className="text-sm text-muted-foreground">
							{t("manage.noPermissions")}
						</p>
					)}
					{granted.length > 0 && (
						<>
							<p className="text-xs text-muted-foreground">
								{t("manage.approved")}
							</p>
							<ul className="list-disc pl-5 text-sm">
								{granted.map((key) => (
									<li key={key}>{describeCapability(key, t)}</li>
								))}
							</ul>
						</>
					)}
					{declared.length > 0 && (
						<>
							<p className="text-xs text-muted-foreground">
								{t("manage.declared")}
							</p>
							<div className="flex flex-wrap gap-1.5">
								{declared.map((permission) => (
									<Badge
										key={permission}
										variant="secondary"
										className="font-mono text-xs"
									>
										{permission}
									</Badge>
								))}
							</div>
						</>
					)}
				</div>
			</PluginSection>
		</div>
	);
}
