import { Bot, KeyRound, Plus, UserRound, Users } from "lucide-react";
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
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { AddMemberAgentPicker } from "./add-member-agent-picker";
import { AddMemberServiceAccountPicker } from "./add-member-service-account-picker";
import { AddMemberUserPicker } from "./add-member-user-picker";
import type { AddMemberMode } from "./use-add-member-candidates";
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
		mode,
		handleModeChange,
		selectedUser,
		setSelectedUser,
		selectedAgent,
		setSelectedAgent,
		selectedServiceAccount,
		setSelectedServiceAccount,
		selectedRoleIds,
		setSelectedRoleIds,
		description,
		setDescription,
		error,
		canInviteServiceAccounts,
		candidates,
		addMutation,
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
					<Tabs
						value={mode}
						onValueChange={(m) => handleModeChange(m as AddMemberMode)}
					>
						<TabsList
							className={`grid h-auto w-full ${canInviteServiceAccounts ? "grid-cols-3" : "grid-cols-2"}`}
						>
							<TabsTrigger value="user" className="py-1.5 text-xs">
								<UserRound />
								{t("team.addMemberDialog.modeUser")}
							</TabsTrigger>
							<TabsTrigger value="agent" className="py-1.5 text-xs">
								<Bot />
								{t("team.addMemberDialog.modeAgent")}
							</TabsTrigger>
							{canInviteServiceAccounts ? (
								<TabsTrigger value="service_account" className="py-1.5 text-xs">
									<KeyRound />
									{t("team.addMemberDialog.modeServiceAccount")}
								</TabsTrigger>
							) : null}
						</TabsList>
					</Tabs>

					{mode === "service_account" ? (
						<AddMemberServiceAccountPicker
							availableServiceAccounts={candidates.availableServiceAccounts}
							selectedServiceAccount={selectedServiceAccount}
							onSelect={setSelectedServiceAccount}
							search={candidates.serviceAccountSearch}
							onSearchChange={candidates.onServiceAccountSearchChange}
							isLoading={candidates.isLoadingServiceAccounts}
							hasMore={!!candidates.hasMoreServiceAccounts}
							isLoadingMore={candidates.isFetchingMoreServiceAccounts}
							isError={candidates.isMoreServiceAccountsError}
							onLoadMore={() => void candidates.fetchMoreServiceAccounts()}
						/>
					) : mode === "agent" ? (
						<AddMemberAgentPicker
							availableAgents={candidates.availableAgents}
							selectedAgent={selectedAgent}
							onSelect={setSelectedAgent}
							search={candidates.agentSearch}
							onSearchChange={candidates.onAgentSearchChange}
							isLoading={candidates.isLoadingAgents}
							hasMore={!!candidates.hasMoreAgents}
							isLoadingMore={candidates.isFetchingMoreAgents}
							isError={candidates.isMoreAgentsError}
							onLoadMore={() => void candidates.fetchMoreAgents()}
						/>
					) : (
						<AddMemberUserPicker
							users={candidates.filteredUsers}
							selectedUser={selectedUser}
							onSelect={setSelectedUser}
							search={candidates.userSearch}
							onSearchChange={candidates.onUserSearchChange}
							isLoading={candidates.isLoadingUsers}
							hasNextPage={!!candidates.hasNextPage}
							isFetchingNextPage={candidates.isFetchingNextPage}
							onLoadMore={() => void candidates.fetchNextPage()}
						/>
					)}

					<div className="space-y-1.5">
						<p className="text-sm font-medium">
							{t("team.addMemberDialog.roleLabel")}
						</p>
						{roleStatus ?? (
							<RoleOptionList
								roles={roles}
								knownRoles={knownRoleChoices}
								remote={roleRemote}
								values={selectedRoleIds}
								onChange={(ids) => setSelectedRoleIds(ids)}
								label={t("team.addMemberDialog.roleLabel")}
								badgeClass={projectPermissionBadgeClass}
							/>
						)}
					</div>

					{mode === "user" && (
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
							<Button
								variant="outline"
								size="sm"
								disabled={addMutation.isPending}
							/>
						}
					>
						{t("team.addMemberDialog.cancel")}
					</DialogClose>
					<Button
						size="sm"
						disabled={!canSubmit}
						onClick={() => addMutation.mutate()}
					>
						{addMutation.isPending ? (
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
