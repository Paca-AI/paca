import { Trash2, UserRound } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import type { ProjectMember } from "@/lib/project-api";

export function RemoveMemberDialog({
	member,
	projectName,
	isPending,
	error,
	onClose,
	onRemove,
}: {
	member: ProjectMember | null;
	projectName?: string;
	isPending: boolean;
	error: unknown;
	onClose: () => void;
	onRemove: () => void;
}) {
	const { t } = useTranslation("projects");
	return (
		<Dialog
			open={!!member}
			onOpenChange={(open) => {
				if (!open && !isPending) onClose();
			}}
		>
			<DialogContent className="sm:max-w-sm">
				<DialogHeader>
					<div className="flex size-10 items-center justify-center rounded-full bg-destructive/10 mb-2">
						<UserRound className="size-5 text-destructive" />
					</div>
					<DialogTitle>{t("team.removeDialog.title")}</DialogTitle>
					<DialogDescription>
						{t("team.removeDialog.removePrefix")}{" "}
						<span className="font-medium text-foreground">
							{member?.full_name || member?.username}
						</span>{" "}
						{t("team.removeDialog.fromInfix")}{" "}
						<span className="font-medium text-foreground">{projectName}</span>
						{t("team.removeDialog.confirmSuffix")}
					</DialogDescription>
				</DialogHeader>
				{error ? (
					<p className="text-xs text-destructive bg-destructive/10 rounded-lg px-3 py-2">
						{getApiErrorCode(error) === ApiErrorCode.ProjectMemberFromGroup
							? t("team.removeDialog.fromGroup")
							: t("team.removeDialog.removeFailed")}
					</p>
				) : null}
				<DialogFooter>
					<DialogClose
						render={<Button variant="outline" size="sm" disabled={isPending} />}
					>
						{t("team.removeDialog.cancel")}
					</DialogClose>
					<Button
						variant="destructive"
						size="sm"
						disabled={isPending}
						onClick={onRemove}
					>
						{isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : (
							<Trash2 className="size-3.5" />
						)}
						{t("team.removeDialog.remove")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
