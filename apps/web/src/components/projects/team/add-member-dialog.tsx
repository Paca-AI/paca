import { Plus, Users } from "lucide-react";
import { useTranslation } from "react-i18next";
import { RoleOptionList } from "@/components/admin/global-roles/role-option-list";
import { useRoleChoices } from "@/components/admin/global-roles/use-role-choices";
import { projectPermissionBadgeClass } from "@/components/projects/roles/utils";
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
import { Textarea } from "@/components/ui/textarea";
import { MemberPicker } from "./member-picker";
import { useAddMemberDialog } from "./use-add-member-dialog";

export function AddMemberDialog({
	open,
	onOpenChange,
	projectId,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
	projectId: string;
}) {
	const { t } = useTranslation("projects");
	const {
		roles,
		knownRoles: knownRoleChoices,
		remote: roleRemote,
		status: roleStatus,
	} = useRoleChoices(open, [], projectId);
	const {
		selection,
		description,
		setDescription,
		error,
		isSubmitting,
		handleSubmit,
		canSubmit,
		handleClose,
	} = useAddMemberDialog({ open, onOpenChange, projectId });

	return (
		<Dialog
			open={open}
			onOpenChange={(v) => {
				if (!v) handleClose();
			}}
		>
			<DialogContent className="sm:max-w-xl">
				<DialogHeader>
					<div className="flex size-10 items-center justify-center rounded-full bg-primary/10 mb-2">
						<Users className="size-5 text-primary" />
					</div>
					<DialogTitle>{t("team.addMemberDialog.title")}</DialogTitle>
					<DialogDescription>
						{t("team.addMemberDialog.description")}
					</DialogDescription>
				</DialogHeader>

				<div className="space-y-4 py-1">
					<MemberPicker selection={selection} />

					<div className="space-y-1.5">
						<p className="text-sm font-medium">
							{t("team.addMemberDialog.roleLabel")}
						</p>
						{roleStatus ?? (
							<RoleOptionList
								roles={roles}
								knownRoles={knownRoleChoices}
								remote={roleRemote}
								values={selection.roleIds}
								onChange={selection.onRoleIdsChange}
								label={t("team.addMemberDialog.roleLabel")}
								badgeClass={projectPermissionBadgeClass}
							/>
						)}
					</div>

					{selection.mode === "user" && (
						<div className="space-y-1.5">
							<p className="text-sm font-medium">
								{t("team.descriptionChip.title")}
							</p>
							<Textarea
								value={description}
								onChange={(e) => setDescription(e.target.value)}
								placeholder={t("team.descriptionChip.placeholder")}
								rows={2}
								className="text-sm"
							/>
							<p className="text-xs text-muted-foreground">
								{t("team.descriptionChip.hint")}
							</p>
						</div>
					)}

					{error && (
						<p
							role="alert"
							className="text-xs text-destructive bg-destructive/10 rounded-lg px-3 py-2"
						>
							{error}
						</p>
					)}
				</div>

				<DialogFooter>
					<DialogClose
						render={
							<Button variant="outline" size="sm" disabled={isSubmitting} />
						}
					>
						{t("team.addMemberDialog.cancel")}
					</DialogClose>
					<Button size="sm" disabled={!canSubmit} onClick={handleSubmit}>
						{isSubmitting ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : (
							<Plus className="size-3.5" />
						)}
						{t("team.addMemberDialog.addMember")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
