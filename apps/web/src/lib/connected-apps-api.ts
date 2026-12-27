import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** An app the user signed in with OAuth, for themselves or for an agent. */
export interface ConnectedApp {
	clientId: string;
	clientName: string;
	/** Set when the app acts as an agent. */
	agentId?: string;
	agentName?: string;
	redirectHost: string;
	scopes: string[];
	createdAt: string;
	lastUsedAt: string | null;
}

export const connectedAppsQueryOptions = queryOptions({
	queryKey: ["auth", "connected-apps"],
	queryFn: async () => {
		const { data } = await apiClient.instance.get<
			SuccessEnvelope<ConnectedApp[]>
		>("/users/me/oauth-connectors");
		return data.data;
	},
	// The route is absent when the server has OAuth off.
	retry: false,
});

/** Ends an app's access: its tokens stop working immediately. */
export async function revokeConnectedApp(clientId: string): Promise<void> {
	await apiClient.instance.delete(
		`/users/me/oauth-connectors/${encodeURIComponent(clientId)}`,
	);
}
