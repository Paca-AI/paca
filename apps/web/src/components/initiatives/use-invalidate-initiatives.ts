import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { initiativesKey } from "@/lib/initiative-api";

/** Refetches every initiative query: one edit moves the list, the page and
 *  the progress together. */
export function useInvalidateInitiatives() {
	const queryClient = useQueryClient();
	return useCallback(
		() => queryClient.invalidateQueries({ queryKey: initiativesKey }),
		[queryClient],
	);
}
