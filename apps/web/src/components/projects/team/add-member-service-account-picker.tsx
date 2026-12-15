import { useTranslation } from "react-i18next";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { Spinner } from "@/components/ui/spinner";
import { serviceAccountAvatar } from "@/lib/provider-logos";
import type { ServiceAccount } from "@/lib/service-account-api";
import { PickerSearch } from "./picker-controls";

export function AddMemberServiceAccountPicker({
	availableServiceAccounts,
	selectedServiceAccount,
	onSelect,
	search,
	onSearchChange,
	isLoading,
	hasMore,
	isLoadingMore,
	isError,
	onLoadMore,
}: {
	availableServiceAccounts: ServiceAccount[];
	selectedServiceAccount: ServiceAccount | null;
	onSelect: (account: ServiceAccount | null) => void;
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
				{t("team.addMemberDialog.serviceAccountLabel")}
			</p>
			{selectedServiceAccount ? (
				<div className="flex items-center gap-3 rounded-lg border border-primary/40 bg-primary/5 px-3 py-2">
					<EntityAvatar
						{...serviceAccountAvatar(selectedServiceAccount)}
						size="md"
					/>
					<div className="min-w-0 flex-1">
						<span className="text-sm font-medium">
							{selectedServiceAccount.name}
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
						placeholder={t(
							"team.addMemberDialog.searchServiceAccountsPlaceholder",
						)}
					/>
					<div className="max-h-52 overflow-y-auto p-1">
						{isLoading ? (
							<div className="flex items-center justify-center py-4">
								<Spinner aria-hidden="true" className="text-muted-foreground" />
							</div>
						) : availableServiceAccounts.length === 0 ? (
							<p className="py-4 text-center text-xs text-muted-foreground">
								{search
									? t("team.addMemberDialog.noServiceAccountsMatch")
									: t("team.addMemberDialog.noServiceAccountsAvailable")}
							</p>
						) : (
							availableServiceAccounts.map((account) => (
								<button
									key={account.id}
									type="button"
									className="flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-sm transition-colors hover:bg-accent"
									onClick={() => onSelect(account)}
								>
									<EntityAvatar {...serviceAccountAvatar(account)} size="md" />
									<div className="min-w-0 flex-1">
										<span className="font-medium truncate block">
											{account.name}
										</span>
										{account.description ? (
											<span className="text-xs text-muted-foreground truncate block">
												{account.description}
											</span>
										) : null}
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
