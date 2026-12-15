import { useTranslation } from "react-i18next";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { Spinner } from "@/components/ui/spinner";
import type { ChattableAgent } from "@/lib/agent-api";
import { agentAvatar } from "@/lib/provider-logos";
import { PickerSearch } from "./picker-controls";

export function AddMemberAgentPicker({
	availableAgents,
	selectedAgent,
	onSelect,
	search,
	onSearchChange,
	isLoading,
	hasMore,
	isLoadingMore,
	isError,
	onLoadMore,
}: {
	availableAgents: ChattableAgent[];
	selectedAgent: ChattableAgent | null;
	onSelect: (agent: ChattableAgent | null) => void;
	search: string;
	onSearchChange: (value: string) => void;
	isLoading: boolean;
	hasMore: boolean;
	isLoadingMore: boolean;
	isError: boolean;
	onLoadMore: () => void;
}) {
	const { t } = useTranslation("projects");
	return (
		<div className="space-y-1.5">
			<p className="text-sm font-medium">
				{t("team.addMemberDialog.agentLabel")}
			</p>
			{selectedAgent ? (
				<div className="flex items-center gap-3 rounded-lg border border-primary/40 bg-primary/5 px-3 py-2">
					<EntityAvatar {...agentAvatar(selectedAgent)} size="md" />
					<div className="min-w-0 flex-1">
						<span className="text-sm font-medium">{selectedAgent.name}</span>
						<span className="ml-2 text-xs text-muted-foreground">
							@{selectedAgent.handle}
						</span>
					</div>
					<button
						type="button"
						className="text-xs text-muted-foreground hover:text-foreground"
						onClick={() => onSelect(null)}
					>
						{t("team.addMemberDialog.change")}
					</button>
				</div>
			) : (
				<div className="rounded-lg border border-border overflow-hidden">
					<PickerSearch
						value={search}
						onChange={onSearchChange}
						placeholder={t("team.addMemberDialog.searchAgentsPlaceholder")}
					/>
					<div className="max-h-52 overflow-y-auto p-1">
						{isLoading ? (
							<div className="flex items-center justify-center py-4">
								<Spinner aria-hidden="true" className="text-muted-foreground" />
							</div>
						) : availableAgents.length === 0 ? (
							<p className="py-4 text-center text-xs text-muted-foreground">
								{search
									? t("team.addMemberDialog.noAgentsMatch")
									: t("team.addMemberDialog.noAgentsAvailable")}
							</p>
						) : (
							availableAgents.map((agent) => (
								<button
									key={agent.id}
									type="button"
									className="flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-sm transition-colors hover:bg-accent"
									onClick={() => onSelect(agent)}
								>
									<EntityAvatar {...agentAvatar(agent)} size="md" />
									<div className="min-w-0 flex-1">
										<span className="font-medium truncate block">
											{agent.name}
										</span>
										<span className="text-xs text-muted-foreground truncate block">
											@{agent.handle}
										</span>
									</div>
								</button>
							))
						)}
						<LoadMoreSentinel
							compact
							hasMore={hasMore}
							isLoadingMore={isLoadingMore}
							isError={isError}
							onLoadMore={onLoadMore}
						/>
					</div>
				</div>
			)}
		</div>
	);
}
