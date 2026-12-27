import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import { useExistingMemberIds } from "@/hooks/use-existing-member-ids";
import { usersInfiniteQueryOptions } from "@/lib/admin-api";
import { chattableAgentsInfiniteQueryOptions } from "@/lib/agent-api";
import { serviceAccountsInfiniteQueryOptions } from "@/lib/service-account-api";

const MIN_VISIBLE_USER_ROWS = 5;

export type AddMemberMode = "user" | "agent" | "service_account";

/** Where to add somebody. The members of a project are looked up; elsewhere the
 *  caller knows them, or not yet. */
export type MemberTarget =
	| { projectId: string; existingIds?: undefined }
	| { projectId?: undefined; existingIds: Set<string> | undefined };

/** The candidates that are no members yet. Those not looked up so far are held
 *  back. */
function useNewcomers<T extends { id: string }>(
	{ projectId = "", existingIds }: MemberTarget,
	candidates: T[],
	enabled: boolean,
): T[] {
	const ids = useMemo(() => candidates.map((c) => c.id), [candidates]);
	const lookup = useExistingMemberIds(projectId, ids, enabled && !!projectId);
	return useMemo(
		() =>
			candidates.filter(({ id }) =>
				existingIds
					? !existingIds.has(id)
					: lookup.resolvedIds.has(id) && !lookup.existingIds.has(id),
			),
		[candidates, existingIds, lookup],
	);
}

export function useAddMemberCandidates({
	open,
	mode,
	canReadUsers,
	canInviteServiceAccounts,
	...target
}: MemberTarget & {
	open: boolean;
	mode: AddMemberMode;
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
		...chattableAgentsInfiniteQueryOptions(
			debouncedAgentSearch,
			target.projectId,
		),
		enabled: open && mode === "agent",
		placeholderData: keepPreviousData,
	});
	const allAgents = useMemo(
		() => agentPages?.pages.flatMap((p) => p.items) ?? [],
		[agentPages],
	);
	const availableAgents = useNewcomers(
		target,
		allAgents,
		open && mode === "agent",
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
	const availableServiceAccounts = useNewcomers(
		target,
		allServiceAccounts,
		open && mode === "service_account",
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
	const filteredUsers = useNewcomers(
		target,
		usersData,
		open && mode === "user",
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
