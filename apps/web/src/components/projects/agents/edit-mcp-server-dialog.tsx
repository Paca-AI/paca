import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Server } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import {
	type AgentMCPServer,
	agentMCPServersQueryOptions,
	globalAgentMCPServersQueryOptions,
	listGlobalMCPServers,
	listMCPServers,
	type MCPServerUpdate,
	updateGlobalMCPServer,
	updateMCPServer,
} from "@/lib/agent-api";
import {
	ApiErrorCode,
	getApiErrorCode,
	getApiErrorMessage,
} from "@/lib/api-error";
import {
	mergeValues,
	NameValueFields,
	rowsProblem,
	savedRows,
} from "./name-value-fields";

const splitArgs = (text: string) =>
	text.split("\n").filter((line) => line.trim());

/**
 * Edits one MCP server. Mount it when the dialog opens and unmount it when it
 * closes, so that no typed secret outlives it.
 */
export function EditMCPServerDialog({
	projectId,
	agentId,
	server,
	onClose,
}: {
	projectId?: string;
	agentId: string;
	server: AgentMCPServer;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const fieldId = useId();

	// A stdio server runs a command and gets env; an http or sse one is called
	// at a URL with headers.
	const isStdio = server.transport === "stdio";
	const initialTarget = (isStdio ? server.command : server.url) ?? "";
	// One argument per line: joined with spaces, an argument that contains one
	// could not be told apart from two.
	const initialArgs = (server.args ?? []).join("\n");
	const [initialEnv] = useState(() => savedRows(server.env));
	const [initialHeaders] = useState(() => savedRows(server.headers));

	const [target, setTarget] = useState(initialTarget);
	const [args, setArgs] = useState(initialArgs);
	const [env, setEnv] = useState(initialEnv);
	const [headers, setHeaders] = useState(initialHeaders);

	const targetChanged = target.trim() !== initialTarget.trim();
	const argsChanged =
		splitArgs(args).join("\n") !== splitArgs(initialArgs).join("\n");
	const envChanged = env !== initialEnv;
	const headersChanged = headers !== initialHeaders;
	// The API refuses to send a stored value somewhere new. It allows the empty
	// values of an import, which look the same here, so this warns and lets the
	// API decide.
	const needsReentry =
		(targetChanged || argsChanged) &&
		(isStdio ? env : headers).some((row) => row.saved && !row.value);

	const refreshList = () =>
		qc.invalidateQueries({
			queryKey: (projectId
				? agentMCPServersQueryOptions(projectId, agentId)
				: globalAgentMCPServersQueryOptions(agentId)
			).queryKey,
		});

	const updateMutation = useMutation({
		meta: { success: "updated", subject: "mcpServer", silent: true },
		mutationFn: async () => {
			// Only what was edited: a map replaces the stored one.
			const payload: MCPServerUpdate = {};
			if (targetChanged) payload[isStdio ? "command" : "url"] = target.trim();
			if (argsChanged) payload.args = splitArgs(args);
			if (envChanged || headersChanged) {
				// Someone else may have added or removed names since the dialog opened.
				const servers = await (projectId
					? listMCPServers(projectId, agentId)
					: listGlobalMCPServers(agentId));
				// For a server that is gone, the update below fails and says so.
				const stored = servers.find((s) => s.id === server.id) ?? server;
				if (envChanged) {
					payload.env = mergeValues(env, server.env, stored.env);
				}
				if (headersChanged) {
					payload.headers = mergeValues(
						headers,
						server.headers,
						stored.headers,
					);
				}
			}
			return projectId
				? updateMCPServer(projectId, agentId, server.id, payload)
				: updateGlobalMCPServer(agentId, server.id, payload);
		},
		onSuccess: async () => {
			// Closes once the list is fresh, so that reopening shows what was saved.
			await refreshList();
			onClose();
		},
		// The refusal may be about a name that was added after the dialog opened.
		onError: () => {
			void refreshList();
		},
	});

	// A save under way closes the dialog itself when it is done.
	const close = () => {
		if (!updateMutation.isPending) onClose();
	};

	const errorMessage = () => {
		switch (getApiErrorCode(updateMutation.error)) {
			case ApiErrorCode.AgentMCPSecretsReentryRequired:
				return t("agents.detail.mcp.editDialog.reentryRefused");
			case ApiErrorCode.Forbidden:
				return (
					getApiErrorMessage(updateMutation.error) ??
					t("agents.detail.mcp.editDialog.updateFailed")
				);
			default:
				return t("agents.detail.mcp.editDialog.updateFailed");
		}
	};

	return (
		<Dialog open onOpenChange={(open) => !open && close()}>
			<DialogContent className="flex max-h-[calc(100dvh_-_2rem)] flex-col overflow-hidden sm:max-w-lg">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<Server className="size-4 text-primary" />
						{t("agents.detail.mcp.editDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.mcp.editDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="min-h-0 flex-1 space-y-4 overflow-y-auto py-2">
					<dl className="grid grid-cols-2 gap-3">
						<div className="min-w-0">
							<dt className="text-xs text-muted-foreground">
								{t("agents.detail.mcp.addDialog.serverNameLabel")}
							</dt>
							<dd className="truncate font-medium">{server.server_name}</dd>
						</div>
						<div className="min-w-0">
							<dt className="text-xs text-muted-foreground">
								{t("agents.detail.mcp.addDialog.transportLabel")}
							</dt>
							<dd className="font-medium">{server.transport}</dd>
						</div>
					</dl>
					<div className="space-y-1.5">
						<Label htmlFor={`${fieldId}-target`}>
							{isStdio
								? t("agents.detail.mcp.addDialog.commandLabel")
								: t("agents.detail.mcp.addDialog.urlLabel")}
						</Label>
						<Input
							id={`${fieldId}-target`}
							value={target}
							onChange={(e) => setTarget(e.target.value)}
						/>
					</div>
					{isStdio && (
						<div className="space-y-1.5">
							<Label htmlFor={`${fieldId}-args`}>
								{t("agents.detail.mcp.addDialog.argsLabel")}{" "}
								<span className="text-xs font-normal text-muted-foreground">
									{t("agents.detail.mcp.editDialog.argsHint")}
								</span>
							</Label>
							<Textarea
								id={`${fieldId}-args`}
								className="max-h-40 font-mono text-xs"
								value={args}
								onChange={(e) => setArgs(e.target.value)}
							/>
						</div>
					)}
					{/* A bundle or the API can store the other kind too. */}
					{(isStdio || initialEnv.length > 0) && (
						<NameValueFields kind="env" rows={env} onChange={setEnv} />
					)}
					{(!isStdio || initialHeaders.length > 0) && (
						<NameValueFields
							kind="header"
							rows={headers}
							onChange={setHeaders}
						/>
					)}
					{needsReentry && !updateMutation.isError && (
						<InlineNotice tone="warning">
							{t("agents.detail.mcp.editDialog.reentryWarning")}
						</InlineNotice>
					)}
					{updateMutation.isError && (
						<InlineNotice tone="error">{errorMessage()}</InlineNotice>
					)}
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={close}>
						{t("agents.detail.mcp.addDialog.cancel")}
					</Button>
					<Button
						onClick={() => updateMutation.mutate()}
						disabled={
							!target.trim() ||
							!(targetChanged || argsChanged || envChanged || headersChanged) ||
							rowsProblem(env, "env") !== null ||
							rowsProblem(headers, "header") !== null ||
							updateMutation.isPending
						}
					>
						{updateMutation.isPending ? (
							<Spinner aria-hidden="true" />
						) : (
							t("agents.detail.overview.saveChanges")
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
