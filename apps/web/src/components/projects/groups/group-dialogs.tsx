import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FolderPen, FolderPlus } from "lucide-react";
import { useState } from "react";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import {
	createProjectGroup,
	deleteProjectGroup,
	PROJECT_GROUP_NAME_MAX_LENGTH,
	type ProjectGroup,
	renameProjectGroup,
} from "@/lib/project-group-api";

/** Creates a group, or renames `group`. */
export function GroupNameDialog({
	group,
	onClose,
}: {
	group?: ProjectGroup;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [name, setName] = useState(group?.name ?? "");
	const trimmed = name.trim();

	const save = useMutation({
		meta: { success: group ? "renamed" : "created", subject: "projectGroup" },
		mutationFn: () =>
			group
				? renameProjectGroup(group.id, trimmed)
				: createProjectGroup(trimmed),
		// A new name also changes where the group's projects are listed. Also
		// after an error: the group may be gone.
		onSettled: async (_data, error) => {
			await queryClient.invalidateQueries({ queryKey: ["projects", "all"] });
			if (!error) onClose();
		},
	});
	const canSave = !!trimmed && trimmed !== group?.name && !save.isPending;
	const Icon = group ? FolderPen : FolderPlus;

	return (
		<Dialog open onOpenChange={(open) => !open && !save.isPending && onClose()}>
			<DialogContent className="sm:max-w-md">
				<form
					className="contents"
					onSubmit={(e) => {
						e.preventDefault();
						if (canSave) save.mutate();
					}}
				>
					<DialogHeader>
						<div className="mb-2 flex size-10 items-center justify-center rounded-xl bg-primary/10">
							<Icon className="size-5 text-primary" />
						</div>
						<DialogTitle className="font-[Syne]">
							{group
								? t("projectGroups.renameDialog.title")
								: t("projectGroups.createDialog.title")}
						</DialogTitle>
						<DialogDescription>
							{group
								? t("projectGroups.renameDialog.description")
								: t("projectGroups.createDialog.description")}
						</DialogDescription>
					</DialogHeader>
					<div className="space-y-1.5">
						<Label htmlFor="project-group-name">
							{t("projectGroups.nameLabel")}
						</Label>
						<Input
							id="project-group-name"
							value={name}
							onChange={(e) => setName(e.target.value)}
							placeholder={t("projectGroups.namePlaceholder")}
							maxLength={PROJECT_GROUP_NAME_MAX_LENGTH}
							autoComplete="off"
						/>
					</div>
					<DialogFooter>
						<DialogClose
							render={
								<Button
									type="button"
									variant="outline"
									size="sm"
									disabled={save.isPending}
								/>
							}
						>
							{t("projectGroups.cancel")}
						</DialogClose>
						<Button type="submit" size="sm" disabled={!canSave}>
							{save.isPending && (
								<Spinner aria-hidden="true" className="size-3.5" />
							)}
							{group
								? t("projectGroups.renameDialog.submit")
								: t("projectGroups.createDialog.submit")}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}

/** Asks before deleting `group`. */
export function DeleteGroupDialog({
	group,
	onClose,
}: {
	group: ProjectGroup;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const remove = useMutation({
		meta: { success: "deleted", subject: "projectGroup" },
		mutationFn: () => deleteProjectGroup(group.id),
		// Every cached project of the group names it. Also after an error: the
		// group may be gone.
		onSettled: async (_data, error) => {
			await queryClient.invalidateQueries({ queryKey: ["projects"] });
			if (!error) onClose();
		},
	});

	return (
		<AlertDialog
			open
			onOpenChange={(open) => !open && !remove.isPending && onClose()}
		>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>
						{t("projectGroups.deleteDialog.title")}
					</AlertDialogTitle>
					<AlertDialogDescription className="break-words">
						{t("projectGroups.deleteDialog.description", { name: group.name })}
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel disabled={remove.isPending}>
						{t("projectGroups.cancel")}
					</AlertDialogCancel>
					<AlertDialogAction
						variant="destructive"
						disabled={remove.isPending}
						focusableWhenDisabled
						onClick={() => remove.mutate()}
					>
						{t("projectGroups.deleteDialog.submit")}
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}
