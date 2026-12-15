import { Search } from "lucide-react";
import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { Spinner } from "@/components/ui/spinner";
import type { User } from "@/lib/admin-api";
import { userAvatar } from "@/lib/provider-logos";
import { createLoadMoreScrollHandler } from "@/lib/scroll-pagination";
import { UserPickerItem } from "./picker-controls";

export function AddMemberUserPicker({
	users,
	selectedUser,
	onSelect,
	search,
	onSearchChange,
	isLoading,
	hasNextPage,
	isFetchingNextPage,
	onLoadMore,
}: {
	users: User[];
	selectedUser: User | null;
	onSelect: (user: User | null) => void;
	search: string;
	onSearchChange: (value: string) => void;
	isLoading: boolean;
	hasNextPage: boolean;
	isFetchingNextPage: boolean;
	onLoadMore: () => void;
}) {
	const { t } = useTranslation("projects");
	const searchRef = useRef<HTMLInputElement>(null);
	const selectedUserId = selectedUser?.id ?? null;
	useEffect(() => {
		if (!selectedUser) searchRef.current?.focus();
	}, [selectedUser]);
	const handleUsersListScroll = createLoadMoreScrollHandler({
		hasMore: hasNextPage,
		isLoadingMore: isFetchingNextPage,
		onLoadMore,
	});

	return (
		<div className="space-y-1.5">
			<p className="text-sm font-medium">
				{t("team.addMemberDialog.userLabel")}
			</p>
			{selectedUser ? (
				<div className="flex items-center gap-3 rounded-lg border border-primary/40 bg-primary/5 px-3 py-2">
					<EntityAvatar {...userAvatar(selectedUser)} size="md" />
					<div className="min-w-0 flex-1">
						<span className="text-sm font-medium">
							{selectedUser.full_name || selectedUser.username}
						</span>
						{selectedUser.full_name && (
							<span className="ml-2 text-xs text-muted-foreground">
								@{selectedUser.username}
							</span>
						)}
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
					<div className="flex items-center gap-2 px-3 py-2 border-b border-border/50">
						<Search className="size-3.5 shrink-0 text-muted-foreground" />
						<input
							ref={searchRef}
							className="flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
							placeholder={t("team.addMemberDialog.searchPlaceholder")}
							value={search}
							onChange={(e) => onSearchChange(e.target.value)}
						/>
					</div>
					<div
						className="max-h-44 overflow-y-auto p-1"
						onScroll={handleUsersListScroll}
					>
						{isLoading ? (
							<div className="flex items-center justify-center py-4">
								<Spinner aria-hidden="true" className="text-muted-foreground" />
							</div>
						) : users.length === 0 ? (
							<p className="py-4 text-center text-xs text-muted-foreground">
								{search
									? t("team.addMemberDialog.noUsersMatch")
									: t("team.addMemberDialog.noUsersAvailable")}
							</p>
						) : (
							users.map((user: User) => (
								<UserPickerItem
									key={user.id}
									user={user}
									selected={selectedUserId === user.id}
									onSelect={onSelect}
								/>
							))
						)}
						{isFetchingNextPage && (
							<div className="flex items-center justify-center gap-1.5 py-2 text-xs text-muted-foreground">
								<Spinner aria-hidden="true" className="size-3" />
								{t("team.addMemberDialog.loadingMore")}
							</div>
						)}
					</div>
				</div>
			)}
		</div>
	);
}
