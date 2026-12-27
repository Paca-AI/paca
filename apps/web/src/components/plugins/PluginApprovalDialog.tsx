import { useTranslation } from "react-i18next";

import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { describeCapability } from "./plugin-display";
import type { ApprovalRequest } from "./use-plugin-actions";

export function PluginApprovalDialog({
	approval,
	onClose,
}: {
	approval: ApprovalRequest | null;
	onClose: () => void;
}) {
	const { t } = useTranslation("plugins");
	return (
		<AlertDialog
			open={approval !== null}
			onOpenChange={(open) => !open && onClose()}
		>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>
						{t("marketplace.card.permissions.dialogTitle")}
					</AlertDialogTitle>
					<AlertDialogDescription>
						{t("marketplace.card.permissions.dialogDescription", {
							plugin: approval?.pluginName,
						})}
					</AlertDialogDescription>
				</AlertDialogHeader>
				<ul className="list-disc space-y-1 pl-5 text-sm">
					{approval?.keys.map((key) => (
						<li key={key}>{describeCapability(key, t)}</li>
					))}
				</ul>
				<AlertDialogFooter>
					<AlertDialogCancel>
						{t("marketplace.card.permissions.cancel")}
					</AlertDialogCancel>
					<AlertDialogAction
						onClick={() => {
							approval?.approve();
							onClose();
						}}
					>
						{t("marketplace.card.permissions.confirm")}
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}
