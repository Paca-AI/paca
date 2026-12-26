import { Bot, KeyRound, UserRound } from "lucide-react";
import { useTranslation } from "react-i18next";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { AddMemberAgentPicker } from "./add-member-agent-picker";
import { AddMemberServiceAccountPicker } from "./add-member-service-account-picker";
import { AddMemberUserPicker } from "./add-member-user-picker";
import type { AddMemberMode } from "./use-add-member-candidates";
import type { MemberSelection } from "./use-member-selection";

/** Picks a person, an agent or a service account to add. */
export function MemberPicker({ selection }: { selection: MemberSelection }) {
	const { t } = useTranslation("projects");
	const { mode, candidates, canInviteServiceAccounts } = selection;
	return (
		<>
			<Tabs
				value={mode}
				onValueChange={(m) => selection.onModeChange(m as AddMemberMode)}
			>
				<TabsList
					className={`grid h-auto w-full max-sm:[&_svg]:hidden ${canInviteServiceAccounts ? "grid-cols-3" : "grid-cols-2"}`}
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
					selectedServiceAccount={selection.serviceAccount}
					onSelect={selection.onServiceAccountChange}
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
					selectedAgent={selection.agent}
					onSelect={selection.onAgentChange}
					search={candidates.agentSearch}
					onSearchChange={candidates.onAgentSearchChange}
					isLoading={candidates.isLoadingAgents}
					hasMore={!!candidates.hasMoreAgents}
					isLoadingMore={candidates.isFetchingMoreAgents}
					isError={candidates.isMoreAgentsError}
					onLoadMore={() => void candidates.fetchMoreAgents()}
				/>
			) : selection.mayNotReadUsers ? (
				<InlineNotice tone="info">
					{t("team.addMemberDialog.noUserAccess")}
				</InlineNotice>
			) : (
				<AddMemberUserPicker
					users={candidates.filteredUsers}
					selectedUser={selection.user}
					onSelect={selection.onUserChange}
					search={candidates.userSearch}
					onSearchChange={candidates.onUserSearchChange}
					isLoading={candidates.isLoadingUsers}
					hasNextPage={!!candidates.hasNextPage}
					isFetchingNextPage={candidates.isFetchingNextPage}
					onLoadMore={() => void candidates.fetchNextPage()}
				/>
			)}
		</>
	);
}
