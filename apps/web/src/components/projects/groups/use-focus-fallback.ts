import { type RefObject, useEffect, useRef } from "react";

/** Moving a project, removing its star, deleting a group or removing a member
 *  can take the element that has the focus off the page. `target` takes the focus then. */
export function useFocusFallback(target: RefObject<HTMLElement | null>) {
	const last = useRef<EventTarget | null>(null);
	useEffect(() => {
		const remember = (e: FocusEvent) => {
			last.current = e.target;
		};
		document.addEventListener("focusin", remember);
		return () => document.removeEventListener("focusin", remember);
	}, []);
	// After every render, as any of them may have removed the element.
	useEffect(() => {
		const removed = last.current instanceof Node && !last.current.isConnected;
		if (removed && document.activeElement === document.body) {
			target.current?.focus({ preventScroll: true });
		}
	});
}
