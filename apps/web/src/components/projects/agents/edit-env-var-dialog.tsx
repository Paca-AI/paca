import { useMutation, useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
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
import {
	type AgentEnvVar,
	agentEnvVarsQueryOptions,
	globalAgentEnvVarsQueryOptions,
	updateEnvVar,
	updateGlobalEnvVar,
} from "@/lib/agent-api";
import {
	ApiErrorCode,
	getApiErrorCode,
	getApiErrorMessage,
} from "@/lib/api-error";

/**
 * Replaces the value of one of the agent's environment variables. Mount it
 * when the dialog opens and unmount it when it closes, so that no typed secret
 * outlives it.
 */
export function EditEnvVarDialog({
	projectId,
	agentId,
	envVar,
	onClose,
}: {
	projectId?: string;
	agentId: string;
	envVar: AgentEnvVar;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const valueId = useId();
	const [value, setValue] = useState("");

	const updateMutation = useMutation({
		meta: { success: "updated", subject: "envVar", silent: true },
		mutationFn: () =>
			projectId
				? updateEnvVar(projectId, agentId, envVar.id, { value })
				: updateGlobalEnvVar(agentId, envVar.id, { value }),
		onSuccess: () => {
			qc.invalidateQueries({
				queryKey: (projectId
					? agentEnvVarsQueryOptions(projectId, agentId)
					: globalAgentEnvVarsQueryOptions(agentId)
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
			case ApiErrorCode.AgentEnvVarRedirectsApiKey:
				return t("agents.detail.envVars.addDialog.redirectsApiKey");
			case ApiErrorCode.Forbidden:
				return (
					getApiErrorMessage(updateMutation.error) ??
					t("agents.detail.envVars.editDialog.updateFailed")
				);
			default:
				return t("agents.detail.envVars.editDialog.updateFailed");
		}
	};

	return (
		<Dialog open onOpenChange={(open) => !open && close()}>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<KeyRound className="size-4 text-primary" />
						{t("agents.detail.envVars.editDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.envVars.editDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4 py-2">
					<dl>
						<dt className="text-xs text-muted-foreground">
							{t("agents.detail.envVars.addDialog.keyLabel")}
						</dt>
						<dd className="font-mono font-medium break-all">{envVar.key}</dd>
					</dl>
					<div className="space-y-1.5">
						<Label htmlFor={valueId}>
							{t("agents.detail.envVars.editDialog.valueLabel")}
						</Label>
						<Input
							id={valueId}
							type="password"
							// "off" does not stop a browser from filling in the login.
							autoComplete="new-password"
							className="font-mono"
							value={value}
							onChange={(e) => setValue(e.target.value)}
						/>
					</div>
					{updateMutation.isError && (
						<InlineNotice tone="error">{errorMessage()}</InlineNotice>
					)}
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={close}>
						{t("agents.detail.envVars.addDialog.cancel")}
					</Button>
					<Button
						onClick={() => updateMutation.mutate()}
						disabled={!value || updateMutation.isPending}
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
