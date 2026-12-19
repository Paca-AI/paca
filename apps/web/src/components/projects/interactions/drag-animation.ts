/**
 * Drag-and-drop motion for the Board and Table views, on top of native HTML5
 * drag and drop:
 *
 * - while dragging, a gap the size of the dragged task opens where it will
 *   land and the tasks around it slide out of the way;
 * - on drop, the task flies from the pointer into its place.
 *
 * Movement is FLIP: measure, change the layout, then animate each element from
 * its old position with a transform, which the compositor runs off the main
 * thread.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";

/** Marks a draggable task's wrapper; the value is the task id. */
export const DRAG_ITEM_ATTR = "data-drag-item";
/** Marks anything else that should slide when the layout changes. */
export const DRAG_SHIFT_ATTR = "data-drag-shift";
const GAP_ATTR = "data-drag-gap";

const MOVING = `[${DRAG_ITEM_ATTR}], [${DRAG_SHIFT_ATTR}]`;
const SHIFT_MS = 200;
const LAND_MS = 260;
const EASING = "cubic-bezier(0.2, 0, 0, 1)";

interface Session {
	taskId: string;
	source: HTMLElement;
	width: number;
	height: number;
	/** Where the pointer holds the task, from its top-left corner. */
	grabX: number;
	grabY: number;
}

// Shared by every view and group, so a drop target knows the size of a task
// dragged in from another one.
let session: Session | null = null;

function canAnimate(): boolean {
	return (
		typeof Element !== "undefined" &&
		typeof Element.prototype.animate === "function" &&
		!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
	);
}

/** Call from `dragstart` with the dragged task's wrapper. */
export function startDragSession(
	e: React.DragEvent,
	taskId: string,
	source: Element,
): void {
	const el = source as HTMLElement;
	const rect = el.getBoundingClientRect();
	session = {
		taskId,
		source: el,
		width: rect.width,
		height: rect.height,
		grabX: Math.min(Math.max(e.clientX - rect.left, 0), rect.width),
		grabY: Math.min(Math.max(e.clientY - rect.top, 0), rect.height),
	};
}

function measure(): Map<Element, DOMRect> {
	const rects = new Map<Element, DOMRect>();
	for (const el of document.querySelectorAll(MOVING)) {
		rects.set(el, el.getBoundingClientRect());
	}
	return rects;
}

/** Applies a layout change and slides everything it moved into place. */
function withShift(change: () => void): void {
	if (!canAnimate()) {
		change();
		return;
	}
	// Measured with running animations applied, so a move interrupted halfway
	// continues from where it is on screen.
	const before = measure();
	flushSync(change);
	for (const [el] of before) {
		for (const animation of el.getAnimations()) {
			if (animation.id === "drag-shift") animation.cancel();
		}
	}
	for (const [el, from] of before) {
		if (el.isConnected) slide(el, from, el.getBoundingClientRect());
	}
}

function slide(el: Element, from: DOMRect, to: DOMRect): void {
	const dx = from.left - to.left;
	const dy = from.top - to.top;
	if (Math.abs(dx) < 1 && Math.abs(dy) < 1) return;
	const offScreen = (r: DOMRect) => r.bottom < 0 || r.top > window.innerHeight;
	if (offScreen(from) && offScreen(to)) return;
	const animation = el.animate(
		[{ transform: `translate(${dx}px, ${dy}px)` }, { transform: "none" }],
		{ duration: SHIFT_MS, easing: EASING },
	);
	animation.id = "drag-shift";
}

/**
 * Call from the drop event, before the task list changes: the dragged task
 * flies from under the pointer to wherever it ends up.
 */
export function landDrop(e: React.DragEvent): void {
	const drag = session;
	session = null;
	if (!drag || !canAnimate() || !drag.source.isConnected) return;

	const left = e.clientX - drag.grabX;
	const top = e.clientY - drag.grabY;
	const ghost = document.createElement("div");
	ghost.setAttribute("aria-hidden", "true");
	ghost.style.cssText =
		`position:fixed;left:${left}px;top:${top}px;width:${drag.width}px;` +
		`height:${drag.height}px;z-index:1000;pointer-events:none;` +
		"will-change:transform";
	const copy = drag.source.cloneNode(true) as HTMLElement;
	// The copy must not be picked up as a task of its own.
	for (const el of [copy, ...copy.querySelectorAll("*")]) {
		for (const name of el.getAttributeNames()) {
			if (name === "id" || name.startsWith("data-")) el.removeAttribute(name);
		}
	}
	copy.removeAttribute("style");
	copy.className = "";
	ghost.appendChild(copy);
	document.body.appendChild(ghost);

	// Keeps the real task out of sight until the flying copy reaches it, even
	// across the re-renders the move causes.
	const hide = document.createElement("style");
	hide.textContent = `[${DRAG_ITEM_ATTR}="${CSS.escape(drag.taskId)}"]{visibility:hidden}`;
	document.head.appendChild(hide);
	const done = () => {
		ghost.remove();
		hide.remove();
	};

	const before = measure();
	// Two frames: the move is rendered optimistically, just after this event.
	requestAnimationFrame(() =>
		requestAnimationFrame(() => {
			for (const [el, from] of before) {
				if (el.isConnected && el.getAttribute(DRAG_ITEM_ATTR) !== drag.taskId)
					slide(el, from, el.getBoundingClientRect());
			}
			const target = document.querySelector(
				`[${DRAG_ITEM_ATTR}="${CSS.escape(drag.taskId)}"]`,
			);
			const rect = target?.getBoundingClientRect();
			const flight = ghost.animate(
				rect
					? [
							{ transform: "none" },
							{
								transform: `translate(${rect.left - left}px, ${rect.top - top}px)`,
							},
						]
					: // Moved out of this view (filtered, or a collapsed group).
						[{ opacity: 1 }, { opacity: 0, transform: "scale(0.95)" }],
				{ duration: LAND_MS, easing: EASING, fill: "forwards" },
			);
			flight.onfinish = done;
			flight.oncancel = done;
		}),
	);
}

export interface DragGap {
	/** The drop area the gap is in. */
	zone: string;
	/** The task the gap is before; null at the end of the area. */
	beforeId: string | null;
	height: number;
	/** The dragged task has been taken out of the layout. */
	lifted: boolean;
}

/** Where in `container` a task held at `pointerY` would land, judged by what
 *  is on screen. Over the open gap the answer stays `current`, so the tasks
 *  moving aside never change it back. */
function insertionPoint(
	container: Element,
	pointerY: number,
	current: string | null,
): string | null {
	const gap = container.querySelector(`[${GAP_ATTR}]`)?.getBoundingClientRect();
	if (gap && pointerY >= gap.top && pointerY <= gap.bottom) return current;
	for (const item of container.querySelectorAll(`[${DRAG_ITEM_ATTR}]`)) {
		const id = item.getAttribute(DRAG_ITEM_ATTR);
		if (id === session?.taskId) continue;
		const rect = item.getBoundingClientRect();
		// Where it is headed, not where a running slide has it.
		const transform = getComputedStyle(item).transform;
		const slid =
			transform && transform !== "none"
				? new DOMMatrixReadOnly(transform).m42
				: 0;
		if (pointerY < rect.top - slid + rect.height / 2) return id;
	}
	return null;
}

/** The gap of one view or group. */
export function useDragGap() {
	const [gap, setGap] = useState<DragGap | null>(null);
	const gapRef = useRef<DragGap | null>(null);

	const update = useCallback((next: DragGap | null) => {
		const prev = gapRef.current;
		if (
			prev?.zone === next?.zone &&
			prev?.beforeId === next?.beforeId &&
			prev?.lifted === next?.lifted
		)
			return;
		gapRef.current = next;
		withShift(() => setGap(next));
	}, []);

	const clear = useCallback(() => update(null), [update]);

	// A drag that ends elsewhere (cancelled, or dropped outside) closes the gap.
	const open = gap !== null;
	useEffect(() => {
		if (!open) return;
		window.addEventListener("dragend", clear);
		window.addEventListener("drop", clear);
		return () => {
			window.removeEventListener("dragend", clear);
			window.removeEventListener("drop", clear);
		};
	}, [open, clear]);

	/**
	 * Call from the drop area's `dragover`. `ordered` says the task can be
	 * placed anywhere in the area; otherwise the view's sorting decides, and
	 * the gap only shows at the end of an area the task is not already in.
	 */
	const over = useCallback(
		(e: React.DragEvent, zone: string, ordered: boolean) => {
			const container = e.currentTarget;
			// No session: something else is being dragged (a file, a column). No
			// height: nothing is laid out to measure.
			if (!session || container.getBoundingClientRect().height === 0) return;
			const inside = container.contains(session.source);
			if (!ordered && inside) {
				clear();
				return;
			}
			update({
				zone,
				beforeId: ordered
					? insertionPoint(
							container,
							e.clientY,
							gapRef.current?.beforeId ?? null,
						)
					: null,
				height: session.height,
				lifted: ordered,
			});
		},
		[clear, update],
	);

	/** The gap in `zone`, if that is where it is open. */
	const at = useCallback(
		(zone: string) =>
			gapRef.current?.zone === zone ? gapRef.current : undefined,
		[],
	);

	return {
		gap,
		over,
		at,
		clear,
		/** The dragged task, while it is out of the layout. */
		liftedId: gap?.lifted ? (session?.taskId ?? null) : null,
	};
}

/** Takes the dragged task out of the layout but keeps it in the document,
 *  which the browser needs to finish the drag. */
export const LIFTED_CLASS = "pointer-events-none absolute opacity-0";
