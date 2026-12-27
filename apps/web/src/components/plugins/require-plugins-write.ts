import type { QueryClient } from "@tanstack/react-query";
import { redirect } from "@tanstack/react-router";

import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { hasPermission } from "@/lib/permissions";

/** Sends a caller without plugins:write away from the plugin admin pages. */
export async function requirePluginsWrite(queryClient: QueryClient) {
	const permissions = await queryClient
		.fetchQuery(myPermissionsQueryOptions)
		.catch(() => [] as string[]);
	if (!hasPermission(permissions, "plugins:write")) {
		throw redirect({ to: "/home" });
	}
}
