import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, Plug } from "lucide-react";
import { useState } from "react";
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
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import {
	type ConnectedApp,
	connectedAppsQueryOptions,
	revokeConnectedApp,
} from "@/lib/connected-apps-api";

/** The apps signed in with OAuth (MCP clients, the paca CLI, agent bridges),
 * with a way to end any of them. Nothing is shown when the server has OAuth
 * off. */
export function ConnectedAppsCard() {
	const { t, i18n } = useTranslation("profile");
	const {
		data: apps,
		isPending,
		isError,
		error,
	} = useQuery(connectedAppsQueryOptions);
	const [target, setTarget] = useState<ConnectedApp | null>(null);

	const status = (error as { response?: { status?: number } } | null)?.response
		?.status;
	if (status === 404) return null;

	const date = (iso: string) => new Date(iso).toLocaleDateString(i18n.language);

	return (
		<Card>
			<CardHeader>
				<CardTitle>{t("security.connectedApps.title")}</CardTitle>
				<CardDescription className="mt-1">
					{t("security.connectedApps.description")}
				</CardDescription>
			</CardHeader>
			<CardContent>
				{isPending ? (
					<Skeleton className="h-12 w-full" />
				) : isError ? (
					<InlineNotice tone="error">
						{t("security.connectedApps.errors.load")}
					</InlineNotice>
				) : apps.length === 0 ? (
					<p className="text-sm text-muted-foreground">
						{t("security.connectedApps.empty")}
					</p>
				) : (
					<ul className="divide-y rounded-md border">
						{apps.map((app) => {
							const Icon = app.agentId ? Bot : Plug;
							return (
								<li
									key={`${app.clientId}:${app.agentId ?? ""}`}
									className="flex items-center justify-between gap-3 px-3 py-2.5"
								>
									<div className="flex min-w-0 items-center gap-3">
										<Icon className="size-4 shrink-0 text-muted-foreground" />
										<div className="min-w-0">
											<p className="truncate text-sm font-medium">
												{app.clientName}
											</p>
											<p className="text-xs text-muted-foreground">
												{[
													app.agentId
														? t("security.connectedApps.asAgent", {
																agent: app.agentName,
															})
														: null,
													t("security.connectedApps.connected", {
														date: date(app.createdAt),
													}),
													app.lastUsedAt
														? t("security.connectedApps.lastUsed", {
																date: date(app.lastUsedAt),
															})
														: null,
												]
													.filter(Boolean)
													.join(" · ")}
											</p>
										</div>
									</div>
									<Button
										size="sm"
										variant="ghost"
										aria-label={t("security.connectedApps.revokeLabel", {
											name: app.clientName,
										})}
										onClick={() => setTarget(app)}
									>
										{t("security.connectedApps.revoke")}
									</Button>
								</li>
							);
						})}
					</ul>
				)}
			</CardContent>
			<RevokeDialog target={target} onClose={() => setTarget(null)} />
		</Card>
	);
}

function RevokeDialog({
	target,
	onClose,
}: {
	target: ConnectedApp | null;
	onClose: () => void;
}) {
	const { t } = useTranslation("profile");
	const queryClient = useQueryClient();
	const mutation = useMutation({
		mutationFn: (app: ConnectedApp) => revokeConnectedApp(app.clientId),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: connectedAppsQueryOptions.queryKey,
			});
			onClose();
		},
	});

	const close = () => {
		mutation.reset();
		onClose();
	};

	return (
		<Dialog
			open={target !== null}
			onOpenChange={(open) => {
				if (!open) close();
			}}
		>
			<DialogContent className="max-w-sm">
				<DialogHeader>
					<DialogTitle>{t("security.connectedApps.revokeTitle")}</DialogTitle>
					<DialogDescription>
						{t("security.connectedApps.revokeDescription", {
							name: target?.clientName ?? "",
						})}
					</DialogDescription>
				</DialogHeader>
				{mutation.isError ? (
					<InlineNotice tone="error">
						{t("security.connectedApps.errors.revoke")}
					</InlineNotice>
				) : null}
				<DialogFooter>
					<Button type="button" variant="outline" onClick={close}>
						{t("actions.cancel")}
					</Button>
					<Button
						type="button"
						variant="destructive"
						disabled={mutation.isPending}
						onClick={() => target && mutation.mutate(target)}
					>
						{t("security.connectedApps.confirm")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
