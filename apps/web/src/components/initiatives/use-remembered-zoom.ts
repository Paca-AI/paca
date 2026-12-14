import { useState } from "react";
import { resolveGanttZoom } from "@/components/projects/interactions/gantt-scale";
import type { GanttZoom } from "@/lib/interaction-api";

/** A timeline zoom remembered in this browser; there is no saved view here. */
export function useRememberedZoom(
	name: string,
	fallback: GanttZoom,
): [GanttZoom, (zoom: GanttZoom) => void] {
	const key = `paca:gantt-zoom:${name}`;
	const [zoom, setZoom] = useState<GanttZoom>(() => {
		try {
			const stored = localStorage.getItem(key);
			return stored ? resolveGanttZoom(stored as GanttZoom) : fallback;
		} catch {
			return fallback;
		}
	});
	return [
		zoom,
		(next) => {
			setZoom(next);
			try {
				localStorage.setItem(key, next);
			} catch {
				// Storage unavailable: the choice lasts for this visit.
			}
		},
	];
}
