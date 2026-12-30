import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { UserPlus } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { RoleOptionList } from "@/components/admin/global-roles/role-option-list";
import { useRoleChoices } from "@/components/admin/global-roles/use-role-choices";
import { projectPermissionBadgeClass } from "@/components/projects/roles/utils";
import { EntityAvatar } from "@/components/shared/entity-avatar";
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
import { invalidateMemberDirectory } from "@/lib/member-directory";
import {
	type AccessRequest,
	accessRequestsQueryOptions,
	addProjectMember,
	declineAccessRequest,
	projectMembersKey,
} from "@/lib/project-api";
import { timeAgo } from "@/lib/time-ago";
import { addMemberErrorKey } from "./member-errors";

const nameOf = (request: AccessRequest) =>
	request.full_name || request.username;

/** Who asks to be let into the project, for those who can decide. Nothing is
 *  shown while nobody does. */
export function AccessRequests({
	projectId,
	canApprove,
}: {
	projectId: string;
	/** Approving also takes the right to assign a role. */
	canApprove: boolean;
}) {
	const { t } = useTranslation("projects");
	const { t: tCommon } = useTranslation("common");
	const queryClient = useQueryClient();
	const [approving, setApproving] = useState<AccessRequest | null>(null);
	const { data: requests = [] } = useQuery(
		accessRequestsQueryOptions(projectId),
	);
	const decline = useMutation({
		mutationFn: (userId: string) => declineAccessRequest(projectId, userId),
		onSettled: () =>
			queryClient.invalidateQueries({
				queryKey: accessRequestsQueryOptions(projectId).queryKey,
			}),
	});

	return (
		<>
			{requests.length > 0 && (
				<section
					aria-label={t("team.accessRequests.title")}
					className="px-6 pt-6"
				>
					<h2 className="mb-3 text-xs font-semibold uppercase tracking-widest text-muted-foreground">
						{t("team.accessRequests.title")} · {requests.length}
					</h2>
					<ul className="space-y-2">
						{requests.map((request) => (
							<li
								key={request.user_id}
								className="flex flex-wrap items-center gap-3 rounded-xl border border-primary/30 bg-primary/5 px-4 py-3"
							>
								<EntityAvatar
									name={nameOf(request)}
									avatarUrl={request.avatar_thumb_url}
								/>
								<div className="min-w-0 flex-1 basis-48">
									<p className="truncate text-sm font-medium">
										{nameOf(request)}{" "}
										<span className="text-xs font-normal text-muted-foreground">
											@{request.username} ·{" "}
											{timeAgo(request.created_at, tCommon)}
										</span>
									</p>
									{request.message && (
										<p className="mt-0.5 text-sm break-words whitespace-pre-line text-muted-foreground">
											{request.message}
										</p>
									)}
								</div>
								<div className="flex shrink-0 gap-2">
									<Button
										size="sm"
										variant="outline"
										disabled={
											decline.isPending && decline.variables === request.user_id
										}
										onClick={() => decline.mutate(request.user_id)}
										aria-label={t("team.accessRequests.declineName", {
											name: nameOf(request),
										})}
									>
										{t("team.accessRequests.decline")}
									</Button>
									{canApprove && (
										<Button
											size="sm"
											onClick={() => setApproving(request)}
											aria-label={t("team.accessRequests.approveName", {
												name: nameOf(request),
											})}
										>
											{t("team.accessRequests.approve")}
										</Button>
									)}
								</div>
							</li>
						))}
					</ul>
				</section>
			)}
			{approving && (
				<ApproveDialog
					projectId={projectId}
					request={approving}
					onClose={() => setApproving(null)}
				/>
			)}
		</>
	);
}

function ApproveDialog({
	projectId,
	request,
	onClose,
}: {
	projectId: string;
	request: AccessRequest;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { roles, knownRoles, remote, status } = useRoleChoices(
		true,
		[],
		projectId,
	);
	const [roleIds, setRoleIds] = useState<string[]>([]);
	const approve = useMutation({
		meta: { success: "added", subject: "teamMember", silent: true },
		mutationFn: () =>
			addProjectMember(projectId, {
				user_id: request.user_id,
				role_ids: roleIds,
			}),
		// Also after an error: somebody else may have decided already.
		onSettled: async (_data, error) => {
			await queryClient.invalidateQueries({
				queryKey: projectMembersKey(projectId),
			});
			invalidateMemberDirectory(projectId);
			if (!error) onClose();
		},
	});

	return (
		<Dialog
			open
			onOpenChange={(open) => {
				if (!open && !approve.isPending) onClose();
			}}
		>
			<DialogContent className="sm:max-w-xl">
				<DialogHeader>
					<div className="mb-2 flex size-10 items-center justify-center rounded-full bg-primary/10">
						<UserPlus className="size-5 text-primary" />
					</div>
					<DialogTitle>
						{t("team.accessRequests.dialogTitle", { name: nameOf(request) })}
					</DialogTitle>
					<DialogDescription>
						{t("team.accessRequests.dialogDescription")}
					</DialogDescription>
				</DialogHeader>

				<div className="space-y-4 py-1">
					{status ?? (
						<RoleOptionList
							roles={roles}
							knownRoles={knownRoles}
							remote={remote}
							values={roleIds}
							onChange={setRoleIds}
							label={t("team.addMemberDialog.roleLabel")}
							badgeClass={projectPermissionBadgeClass}
						/>
					)}
					{approve.isError && (
						<p
							role="alert"
							className="rounded-lg bg-destructive/10 px-3 py-2 text-xs text-destructive"
						>
							{t(addMemberErrorKey(approve.error) as never)}
						</p>
					)}
				</div>

				<DialogFooter>
					<DialogClose
						render={
							<Button
								variant="outline"
								size="sm"
								disabled={approve.isPending}
							/>
						}
					>
						{t("team.addMemberDialog.cancel")}
					</DialogClose>
					<Button
						size="sm"
						disabled={roleIds.length === 0 || approve.isPending}
						onClick={() => approve.mutate()}
					>
						{approve.isPending && (
							<Spinner aria-hidden="true" className="size-3.5" />
						)}
						{t("team.accessRequests.approve")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
