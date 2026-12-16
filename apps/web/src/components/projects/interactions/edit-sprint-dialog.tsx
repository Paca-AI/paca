import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useEffect, useState } from "react";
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
import {
	deleteSprint,
	type Sprint,
	type UpdateSprintPayload,
	updateSprint,
} from "@/lib/interaction-api";
import { SprintFormModal } from "./sprint-form-modal";

interface EditSprintDialogProps {
	projectId: string;
	sprint: Sprint;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	/** Called once the sprint is gone, after the dialogs have closed — e.g. to
	 * leave a page that showed it. */
	onDeleted?: () => void;
}

/**
 * The "Edit sprint" dialog — name, goal and dates, plus deleting the sprint
 * behind a confirmation — together with the mutations it runs. Shared by the
 * sprint page's header and the backlog's sprint groups.
 */
export function EditSprintDialog({
	projectId,
	sprint,
	open,
	onOpenChange,
	onDeleted,
}: EditSprintDialogProps) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const sprintId = sprint.id;

	const [error, setError] = useState<string | null>(null);
	const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);

	// A failure from the last time the dialog was open is stale by the next.
	useEffect(() => {
		if (open) setError(null);
	}, [open]);

	// Register a document-level keydown listener while the delete-confirmation
	// modal is open so Escape works regardless of which element currently has
	// focus (mirrors SprintFormModal's own such fallback for the edit dialog
	// stacked underneath it — SprintFormModal suppresses its own Escape
	// handling via `suppressEscape` while this one is open, so only the
	// topmost dialog ever closes).
	useEffect(() => {
		if (!deleteConfirmOpen) return;
		const handleKeyDown = (e: KeyboardEvent) => {
			if (e.key === "Escape") setDeleteConfirmOpen(false);
		};
		document.addEventListener("keydown", handleKeyDown);
		return () => document.removeEventListener("keydown", handleKeyDown);
	}, [deleteConfirmOpen]);

	const updateSprintMutation = useMutation({
		meta: { success: "updated", subject: "sprint" },
		mutationFn: (payload: UpdateSprintPayload) =>
			updateSprint(projectId, sprintId, payload),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: ["projects", projectId, "sprints"] });
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "sprints", sprintId],
			});
			setError(null);
		},
		onError: () => {
			setError(t("layout.sprintDetail.editSprintModal.error"));
		},
	});

	const deleteSprintMutation = useMutation({
		meta: { success: "deleted", subject: "sprint" },
		mutationFn: () => deleteSprint(projectId, sprintId),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: ["projects", projectId, "sprints"] });
			qc.invalidateQueries({ queryKey: ["projects", projectId, "tasks"] });
			// Drop the deleted sprint's own cached detail/tasks queries so the
			// still-warm cache (30s/15s staleTime) can't render a phantom sprint
			// if its URL is revisited before the loader's 404 → backlog redirect.
			qc.removeQueries({
				queryKey: ["projects", projectId, "sprints", sprintId],
			});
			setDeleteConfirmOpen(false);
			onOpenChange(false);
			onDeleted?.();
		},
		onError: () => {
			setDeleteConfirmOpen(false);
			setError(t("layout.sprintDetail.editSprintModal.deleteError"));
		},
	});

	return (
		<>
			<SprintFormModal
				mode="edit"
				sprint={sprint}
				open={open}
				onOpenChange={onOpenChange}
				onSubmit={async (_sid, payload) => {
					await updateSprintMutation.mutateAsync(payload);
				}}
				errorMessage={error}
				onDelete={() => setDeleteConfirmOpen(true)}
				suppressEscape={deleteConfirmOpen}
			/>
			<AlertDialog open={deleteConfirmOpen} onOpenChange={setDeleteConfirmOpen}>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle className="font-[Syne] text-lg font-bold tracking-tight">
							{t("layout.sprintDetail.deleteSprintModal.title")}
						</AlertDialogTitle>
						<AlertDialogDescription>
							{t("layout.sprintDetail.deleteSprintModal.message", {
								name: sprint.name,
							})}
						</AlertDialogDescription>
					</AlertDialogHeader>
					<AlertDialogFooter>
						<AlertDialogCancel>
							{t("layout.sprintDetail.deleteSprintModal.cancel")}
						</AlertDialogCancel>
						<AlertDialogAction
							variant="destructive"
							onClick={() => deleteSprintMutation.mutate()}
							disabled={deleteSprintMutation.isPending}
						>
							<Trash2 data-icon="inline-start" />
							{deleteSprintMutation.isPending
								? t("layout.sprintDetail.deleteSprintModal.deleting")
								: t("layout.sprintDetail.deleteSprintModal.confirm")}
						</AlertDialogAction>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</>
	);
}
