import { useMutation } from "@tanstack/react-query";
import { Download } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import {
	downloadConfigBundle,
	exportAgentsBundle,
} from "@/lib/config-bundle-api";
import { notifyError } from "@/lib/notify";

/** Downloads a project agent's configuration as a paca.config/v1 file. */
export function ExportAgentBundleButton({
	projectId,
	agentId,
	agentHandle,
}: {
	projectId: string;
	agentId: string;
	agentHandle: string;
}) {
	const { t } = useTranslation("projects");
	const mutation = useMutation({
		mutationFn: () => exportAgentsBundle(projectId, [agentId]),
		onSuccess: (bundle) => {
			downloadConfigBundle(bundle, `paca-agent-${agentHandle || agentId}.json`);
		},
		onError: (error) => {
			notifyError(error, t("agents.configBundle.exportFailed"));
		},
	});

	return (
		<Button
			type="button"
			variant="outline"
			size="sm"
			className="gap-1.5"
			disabled={mutation.isPending}
			onClick={() => mutation.mutate()}
		>
			{mutation.isPending ? (
				<Spinner className="size-3.5" />
			) : (
				<Download className="size-3.5" />
			)}
			{mutation.isPending
				? t("agents.configBundle.exporting")
				: t("agents.configBundle.export")}
		</Button>
	);
}
