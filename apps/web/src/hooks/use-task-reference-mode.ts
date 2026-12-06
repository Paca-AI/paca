import { useQuery } from "@tanstack/react-query";
import { useCallback, useSyncExternalStore } from "react";
import { currentUserQueryOptions } from "@/lib/auth-api";

export const taskReferenceModes = ["link", "preview", "chip"] as const;
export type TaskReferenceMode = (typeof taskReferenceModes)[number];
export const defaultTaskReferenceMode: TaskReferenceMode = "preview";

const changeEvent = "paca-task-reference-mode-change";

function subscribe(onChange: () => void) {
	window.addEventListener(changeEvent, onChange);
	window.addEventListener("storage", onChange);
	return () => {
		window.removeEventListener(changeEvent, onChange);
		window.removeEventListener("storage", onChange);
	};
}

export function useTaskReferenceMode() {
	const { data: user } = useQuery(currentUserQueryOptions);
	const key = user ? `paca:task-reference-mode:${user.id}` : null;
	const readMode = useCallback(() => {
		const saved = key && window.localStorage.getItem(key);
		return (
			taskReferenceModes.find((mode) => mode === saved) ??
			defaultTaskReferenceMode
		);
	}, [key]);
	const mode = useSyncExternalStore(
		subscribe,
		readMode,
		() => defaultTaskReferenceMode,
	);

	function setMode(next: TaskReferenceMode) {
		if (!key) return;
		window.localStorage.setItem(key, next);
		window.dispatchEvent(new Event(changeEvent));
	}

	return { mode, setMode };
}
