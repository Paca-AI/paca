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
	NameValueFields,
	rowsProblem,
	rowsToValues,
	savedRows,
} from "./name-value-fields";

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
	const [initialRows] = useState(() =>
		savedRows(isStdio ? server.env : server.headers),
	);

	const [target, setTarget] = useState(initialTarget);
	const [args, setArgs] = useState(initialArgs);
	const [rows, setRows] = useState(initialRows);

	const targetChanged = target !== initialTarget;
	const argsChanged = args !== initialArgs;
	const rowsChanged = rows !== initialRows;
	// The API refuses to send a stored value somewhere new. It allows the empty
	// values of an import, which look the same here, so this warns and lets the
	// API decide.
	const needsReentry =
		(targetChanged || argsChanged) &&
		rows.some((row) => row.saved && !row.value);

	const updateMutation = useMutation({
		meta: { success: "updated", subject: "mcpServer", silent: true },
		mutationFn: () => {
			// Only what was edited: a map replaces the stored one.
			const payload: MCPServerUpdate = {};
			if (targetChanged) payload[isStdio ? "command" : "url"] = target.trim();
			if (argsChanged) {
				payload.args = args.split("\n").filter((line) => line.trim());
			}
			if (rowsChanged) {
				payload[isStdio ? "env" : "headers"] = rowsToValues(rows);
			}
			return projectId
				? updateMCPServer(projectId, agentId, server.id, payload)
				: updateGlobalMCPServer(agentId, server.id, payload);
		},
		onSuccess: () => {
			qc.invalidateQueries({
				queryKey: (projectId
					? agentMCPServersQueryOptions(projectId, agentId)
					: globalAgentMCPServersQueryOptions(agentId)
				).queryKey,
			});
			onClose();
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
					<NameValueFields
						kind={isStdio ? "env" : "header"}
						rows={rows}
						onChange={setRows}
					/>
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
							!(targetChanged || argsChanged || rowsChanged) ||
							rowsProblem(rows) !== null ||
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
