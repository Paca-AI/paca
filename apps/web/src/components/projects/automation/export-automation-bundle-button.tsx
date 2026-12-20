import { useMutation } from "@tanstack/react-query";
import { Download } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import {
	downloadConfigBundle,
	exportConfigBundle,
} from "@/lib/config-bundle-api";
import { notifyError } from "@/lib/notify";

/** Downloads an automation's configuration as a paca.config/v1 file. */
export function ExportAutomationBundleButton({
	projectId,
	automationId,
	automationName,
}: {
	projectId: string;
	automationId: string;
	automationName: string;
}) {
	const { t } = useTranslation("projects");
	const mutation = useMutation({
		mutationFn: () =>
			exportConfigBundle(projectId, { automation_ids: [automationId] }),
		onSuccess: (bundle) => {
			const safeName = automationName.trim().replace(/[^A-Za-z0-9._-]+/g, "-");
			downloadConfigBundle(
				bundle,
				`paca-automation-${safeName || automationId}.json`,
			);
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
