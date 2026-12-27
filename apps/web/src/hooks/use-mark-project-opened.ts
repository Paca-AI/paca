import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import {
	markProjectOpened,
	projectShortlistQueryOptions,
} from "@/lib/project-api";

/** Records a visit to the project, once each time it is opened. For the
 *  project's layout, not its loader, which also runs when a link to the
 *  project is only hovered. */
export function useMarkProjectOpened(projectId: string): void {
	const queryClient = useQueryClient();
	useEffect(() => {
		const { queryKey } = projectShortlistQueryOptions;
		markProjectOpened(projectId)
			// A shortlist still loading for the first time may predate the visit,
			// and invalidating alone would keep waiting for it.
			.then(() => queryClient.cancelQueries({ queryKey }))
			.then(() => queryClient.invalidateQueries({ queryKey }))
			// It only feeds the "recent" list of the project switcher.
			.catch(() => {});
	}, [projectId, queryClient]);
}
