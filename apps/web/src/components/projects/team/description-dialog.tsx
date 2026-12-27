import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { InlineNotice } from "@/components/shared/inline-notice";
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
import { invalidateMemberDirectory } from "@/lib/member-directory";
import {
	type ProjectMember,
	projectMembersKey,
	updateProjectMemberRole,
} from "@/lib/project-api";

// DescriptionDialog lets a manager set a human member's Jev-facing
// description — shown to Jev (the AI decision API) when deciding whether to
// assign this member a task in Auto mode. Agent members don't get one here:
// their description lives on the Agent itself (edited from the agent's own
// detail page) since it doesn't vary per project.
export function DescriptionDialog({
	member,
	projectId,
	open,
	onClose,
}: {
	member: ProjectMember;
	projectId: string;
	open: boolean;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	// null until the text is edited: it then shows the stored description.
	const [draft, setDraft] = useState<string | null>(null);
	const [error, setError] = useState<string | null>(null);
	const value = draft ?? member.description;

	const close = () => {
		setDraft(null);
		setError(null);
		onClose();
	};
	const refresh = async () => {
		await queryClient.invalidateQueries({
			queryKey: projectMembersKey(projectId),
		});
		invalidateMemberDirectory(projectId);
	};

	const mutation = useMutation({
		meta: { success: "updated", subject: "memberDescription" },
		mutationFn: () =>
			updateProjectMemberRole(projectId, member.id, {
				description: value.trim(),
			}),
		onError: () => {
			setError(t("team.descriptionChip.saveFailed"));
			void refresh();
		},
		// Close once the list has the new text, so the old one never flashes.
		onSuccess: async () => {
			await refresh();
			close();
		},
	});

	return (
		<Dialog
			open={open}
			onOpenChange={(next) => {
				if (!next && !mutation.isPending) close();
			}}
		>
			<DialogContent className="sm:max-w-sm">
				<DialogHeader>
					<DialogTitle>{t("team.descriptionChip.edit")}</DialogTitle>
					<p className="truncate pr-6 font-medium">
						{member.full_name || member.username}
					</p>
					<DialogDescription>
						{t("team.descriptionChip.hint")}
					</DialogDescription>
				</DialogHeader>
				<Textarea
					aria-label={t("team.descriptionChip.title")}
					value={value}
					onChange={(e) => setDraft(e.target.value)}
					rows={3}
					className="max-h-[40vh]"
					placeholder={t("team.descriptionChip.placeholder")}
					disabled={mutation.isPending}
				/>
				{error ? <InlineNotice tone="error">{error}</InlineNotice> : null}
				<DialogFooter>
					<DialogClose
						render={
							<Button
								variant="outline"
								size="sm"
								disabled={mutation.isPending}
							/>
						}
					>
						{t("team.removeDialog.cancel")}
					</DialogClose>
					<Button
						size="sm"
						onClick={() => mutation.mutate()}
						disabled={mutation.isPending || value === member.description}
					>
						{mutation.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : null}
						{t("team.descriptionChip.save")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
