import { useCallback, useMemo, useState } from "react";

/**
 * An entry of the Interactions menu a user has pinned to its top: the
 * Timeline, the backlog, or one sprint.
 */
export type InteractionPin = "timeline" | "backlog" | `sprint:${string}`;

export const sprintPin = (sprintId: string): InteractionPin =>
	`sprint:${sprintId}`;

/** The sprint a pin stands for, or null for the Timeline and the backlog. */
export const pinnedSprintId = (pin: InteractionPin): string | null =>
	pin.startsWith("sprint:") ? pin.slice("sprint:".length) : null;

const isPin = (value: unknown): value is InteractionPin =>
	value === "timeline" ||
	value === "backlog" ||
	(typeof value === "string" && value.length > "sprint:".length
		? value.startsWith("sprint:")
		: false);

const storageKey = (projectId: string) =>
	`paca:sidebar-interaction-pins:${projectId}`;

function readPins(projectId: string): InteractionPin[] {
	try {
		const stored = JSON.parse(
			localStorage.getItem(storageKey(projectId)) ?? "",
		);
		return Array.isArray(stored) ? [...new Set(stored.filter(isPin))] : [];
	} catch {
		return [];
	}
}

function writePins(projectId: string, pins: InteractionPin[]) {
	try {
		if (pins.length > 0) {
			localStorage.setItem(storageKey(projectId), JSON.stringify(pins));
		} else {
			localStorage.removeItem(storageKey(projectId));
		}
	} catch {
		/* ignore */
	}
}

/**
 * The entries this user pinned in a project's Interactions menu, in their
 * order. They are personal and live in the browser, like the menu's collapsed
 * sections.
 */
export function useInteractionPins(projectId: string) {
	// Bumped on every write: the list itself is read back from storage, so it
	// follows the project without an effect to reset it.
	const [version, setVersion] = useState(0);
	// biome-ignore lint/correctness/useExhaustiveDependencies: version marks a write to storage
	const pins = useMemo(() => readPins(projectId), [projectId, version]);

	const update = useCallback(
		(change: (pins: InteractionPin[]) => InteractionPin[]) => {
			writePins(projectId, change(readPins(projectId)));
			setVersion((v) => v + 1);
		},
		[projectId],
	);

	/** Pins the entry at the end of the list, or unpins it. */
	const toggle = useCallback(
		(pin: InteractionPin) =>
			update((current) =>
				current.includes(pin)
					? current.filter((other) => other !== pin)
					: [...current, pin],
			),
		[update],
	);

	/** Swaps the places of two pinned entries. */
	const swap = useCallback(
		(a: InteractionPin, b: InteractionPin) =>
			update((current) =>
				current.map((pin) => (pin === a ? b : pin === b ? a : pin)),
			),
		[update],
	);

	return { pins, toggle, swap };
}
