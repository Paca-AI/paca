import { useState } from "react";
import { usePermissions } from "@/hooks/use-permissions";
import type { User } from "@/lib/admin-api";
import type { ChattableAgent } from "@/lib/agent-api";
import type { ServiceAccount } from "@/lib/service-account-api";
import {
	type AddMemberMode,
	type MemberTarget,
	useAddMemberCandidates,
} from "./use-add-member-candidates";

/** Who is being picked in an "add member" dialog, and with which roles. */
export function useMemberSelection({
	open,
	onChange,
	...target
}: MemberTarget & {
	open: boolean;
	/** Called after every pick, so the caller can clear its error. */
	onChange: () => void;
}) {
	const { hasPermission: can, isLoading } = usePermissions();
	const canInviteServiceAccounts = can("service_accounts:read");
	const [mode, setMode] = useState<AddMemberMode>("user");
	const [user, setUser] = useState<User | null>(null);
	const [agent, setAgent] = useState<ChattableAgent | null>(null);
	const [serviceAccount, setServiceAccount] = useState<ServiceAccount | null>(
		null,
	);
	const [roleIds, setRoleIds] = useState<string[]>([]);
	const candidates = useAddMemberCandidates({
		open,
		mode,
		...target,
		canReadUsers: can("users:read"),
		canInviteServiceAccounts,
	});

	function clearPicked() {
		setUser(null);
		setAgent(null);
		setServiceAccount(null);
	}

	function withOnChange<T>(set: (value: T) => void) {
		return (value: T) => {
			set(value);
			onChange();
		};
	}

	return {
		mode,
		onModeChange: (next: AddMemberMode) => {
			setMode(next);
			clearPicked();
			onChange();
		},
		user,
		onUserChange: withOnChange(setUser),
		agent,
		onAgentChange: withOnChange(setAgent),
		serviceAccount,
		onServiceAccountChange: withOnChange(setServiceAccount),
		roleIds,
		onRoleIdsChange: withOnChange(setRoleIds),
		canInviteServiceAccounts,
		/** Without this right there is nobody to pick from, however many exist. */
		mayNotReadUsers: !isLoading && !can("users:read"),
		candidates,
		/** The account picked in the current mode. */
		pickedId: { user, agent, service_account: serviceAccount }[mode]?.id,
		reset: () => {
			setMode("user");
			clearPicked();
			setRoleIds([]);
			candidates.resetSearch();
		},
	};
}

export type MemberSelection = ReturnType<typeof useMemberSelection>;
