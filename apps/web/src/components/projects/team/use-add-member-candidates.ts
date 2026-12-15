import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import { useExistingMemberIds } from "@/hooks/use-existing-member-ids";
import { type User, usersInfiniteQueryOptions } from "@/lib/admin-api";
import { chattableAgentsInfiniteQueryOptions } from "@/lib/agent-api";
import { serviceAccountsInfiniteQueryOptions } from "@/lib/service-account-api";

const MIN_VISIBLE_USER_ROWS = 5;

export type AddMemberMode = "user" | "agent" | "service_account";

export function useAddMemberCandidates({
	open,
	mode,
	projectId,
	canReadUsers,
	canInviteServiceAccounts,
}: {
	open: boolean;
	mode: AddMemberMode;
	projectId: string;
	canReadUsers: boolean;
	canInviteServiceAccounts: boolean;
}) {
	const [agentSearch, setAgentSearch] = useState("");
	const [debouncedAgentSearch, setDebouncedAgentSearch] = useState("");
	const applyAgentSearch = useDebouncedCallback(setDebouncedAgentSearch, 300);
	const [serviceAccountSearch, setServiceAccountSearch] = useState("");
	const [debouncedServiceAccountSearch, setDebouncedServiceAccountSearch] =
		useState("");
	const applyServiceAccountSearch = useDebouncedCallback(
		setDebouncedServiceAccountSearch,
		300,
	);
	const [userSearch, setUserSearch] = useState("");
	const [debouncedUserSearch, setDebouncedUserSearch] = useState("");
	const applyUserSearch = useDebouncedCallback(setDebouncedUserSearch, 300);

	const {
		data: agentPages,
		isLoading: isLoadingAgents,
		fetchNextPage: fetchMoreAgents,
		hasNextPage: hasMoreAgents,
		isFetchingNextPage: isFetchingMoreAgents,
		isFetchNextPageError: isMoreAgentsError,
	} = useInfiniteQuery({
		...chattableAgentsInfiniteQueryOptions(debouncedAgentSearch, projectId),
		enabled: open && mode === "agent",
		placeholderData: keepPreviousData,
	});
	const allAgents = useMemo(
		() => agentPages?.pages.flatMap((p) => p.items) ?? [],
		[agentPages],
	);
	const agentIds = useMemo(() => allAgents.map((a) => a.id), [allAgents]);
	const { existingIds: existingAgentIds, resolvedIds: resolvedAgentIds } =
		useExistingMemberIds(projectId, agentIds, open && mode === "agent");
	const availableAgents = allAgents.filter(
		(a) => resolvedAgentIds.has(a.id) && !existingAgentIds.has(a.id),
	);

	const {
		data: serviceAccountPages,
		isLoading: isLoadingServiceAccounts,
		fetchNextPage: fetchMoreServiceAccounts,
		hasNextPage: hasMoreServiceAccounts,
		isFetchingNextPage: isFetchingMoreServiceAccounts,
		isFetchNextPageError: isMoreServiceAccountsError,
	} = useInfiniteQuery({
		...serviceAccountsInfiniteQueryOptions(debouncedServiceAccountSearch),
		enabled: open && mode === "service_account" && canInviteServiceAccounts,
		placeholderData: keepPreviousData,
	});
	const allServiceAccounts = useMemo(
		() => serviceAccountPages?.pages.flatMap((p) => p.items) ?? [],
		[serviceAccountPages],
	);
	const serviceAccountIds = useMemo(
		() => allServiceAccounts.map((a) => a.id),
		[allServiceAccounts],
	);
	const {
		existingIds: existingServiceAccountIds,
		resolvedIds: resolvedServiceAccountIds,
	} = useExistingMemberIds(
		projectId,
		serviceAccountIds,
		open && mode === "service_account",
	);
	const availableServiceAccounts = allServiceAccounts.filter(
		(a) =>
			resolvedServiceAccountIds.has(a.id) &&
			!existingServiceAccountIds.has(a.id),
	);

	const {
		data: usersPages,
		isLoading: isLoadingUsers,
		isFetchNextPageError,
		isPlaceholderData,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
	} = useInfiniteQuery({
		...usersInfiniteQueryOptions(debouncedUserSearch),
		enabled: open && canReadUsers,
		placeholderData: keepPreviousData,
	});
	const usersData = useMemo(
		() => usersPages?.pages.flatMap((page) => page.items) ?? [],
		[usersPages],
	);
	const userIds = useMemo(() => usersData.map((u) => u.id), [usersData]);
	const { existingIds: existingMemberIds, resolvedIds: resolvedUserIds } =
		useExistingMemberIds(projectId, userIds, open && mode === "user");

	const filteredUsers = useMemo<User[]>(
		() =>
			usersData.filter(
				(u) => resolvedUserIds.has(u.id) && !existingMemberIds.has(u.id),
			),
		[usersData, existingMemberIds, resolvedUserIds],
	);

	useEffect(() => {
		if (
			hasNextPage &&
			!isFetchingNextPage &&
			!isFetchNextPageError &&
			!isPlaceholderData &&
			!isLoadingUsers &&
			filteredUsers.length < MIN_VISIBLE_USER_ROWS
		) {
			void fetchNextPage();
		}
	}, [
		hasNextPage,
		isFetchingNextPage,
		isFetchNextPageError,
		isPlaceholderData,
		isLoadingUsers,
		filteredUsers.length,
		fetchNextPage,
	]);

	return {
		agentSearch,
		onAgentSearchChange: (value: string) => {
			setAgentSearch(value);
			applyAgentSearch(value);
		},
		availableAgents,
		isLoadingAgents,
		fetchMoreAgents,
		hasMoreAgents,
		isFetchingMoreAgents,
		isMoreAgentsError,
		serviceAccountSearch,
		onServiceAccountSearchChange: (value: string) => {
			setServiceAccountSearch(value);
			applyServiceAccountSearch(value);
		},
		availableServiceAccounts,
		isLoadingServiceAccounts,
		fetchMoreServiceAccounts,
		hasMoreServiceAccounts,
		isFetchingMoreServiceAccounts,
		isMoreServiceAccountsError,
		userSearch,
		onUserSearchChange: (value: string) => {
			setUserSearch(value);
			applyUserSearch(value.trim());
		},
		filteredUsers,
		isLoadingUsers,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
		resetSearch: () => {
			setUserSearch("");
			setAgentSearch("");
			setServiceAccountSearch("");
			setDebouncedUserSearch("");
			setDebouncedAgentSearch("");
			setDebouncedServiceAccountSearch("");
			applyUserSearch("");
			applyAgentSearch("");
			applyServiceAccountSearch("");
		},
	};
}
