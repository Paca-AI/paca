/**
 * Drag-and-drop motion for the Board and Table views, on top of native HTML5
 * drag and drop:
 *
 * - while dragging, a gap the size of the dragged task opens where it will
 *   land and the tasks around it slide out of the way;
 * - a task dragged away from where it was leaves no placeholder behind;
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
/** Marks a drop area (a column, group or band); the value is its key. A task
 *  grouped by assignee or tag can be shown in several at once. */
export const DRAG_ZONE_ATTR = "data-drag-zone";
const GAP_ATTR = "data-drag-gap";
/** Set on the dragged task's wrapper while it is out of the layout. An
 *  attribute rather than a class, so re-renders leave it alone. */
const AWAY_ATTR = "data-drag-away";

const MOVING = `[${DRAG_ITEM_ATTR}], [${DRAG_SHIFT_ATTR}]`;
const SHIFT_MS = 200;
const LAND_MS = 260;
const KEEP_AWAY_MS = 400;
const EASING = "cubic-bezier(0.2, 0, 0, 1)";

interface Session {
	taskId: string;
	source: HTMLElement;
	/** The drop area the dragged copy of the task is in. */
	zone: string | null;
	/** The task as it looked before the drag restyled it. */
	copy: HTMLElement;
	width: number;
	height: number;
	/** Where the pointer holds the task, from its top-left corner. */
	grabX: number;
	grabY: number;
	/** Stops following the pointer. */
	unfollow: () => void;
}

const dragEndListeners = new Set<() => void>();

/** Ends the drag for everyone showing it. Deferred, so it never changes state
 *  in the middle of the drop handlers. */
function endDrag(drag: Session): void {
	drag.unfollow();
	setTimeout(() => {
		for (const listener of dragEndListeners) listener();
	});
}

/**
 * Calls `onEnd` when a task drag is over. A view cannot rely on `dragend` for
 * that: a drop that moves the task away can take its element out of the page
 * first, and the browser then never fires it.
 */
export function useDragEnd(onEnd: () => void): void {
	const latest = useRef(onEnd);
	latest.current = onEnd;
	useEffect(() => {
		const listener = () => latest.current();
		dragEndListeners.add(listener);
		return () => {
			dragEndListeners.delete(listener);
		};
	}, []);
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
		zone: zoneOf(el),
		copy: el.cloneNode(true) as HTMLElement,
		width: rect.width,
		height: rect.height,
		grabX: Math.min(Math.max(e.clientX - rect.left, 0), rect.width),
		grabY: Math.min(Math.max(e.clientY - rect.top, 0), rect.height),
		unfollow: () => {},
	};
	const started = session;
	// Over anything but the area it came from (the sidebar, another column,
	// empty space) the task is leaving, and its place closes up.
	const home = el.closest(`[${DRAG_ZONE_ATTR}]`);
	const leave = (over: DragEvent) => {
		if (session?.source === el && home && !home.contains(over.target as Node))
			setAway(true);
	};
	document.addEventListener("dragover", leave);
	started.unfollow = () => document.removeEventListener("dragover", leave);
	// The drag can end anywhere, or nowhere. Listening on the source still
	// works if it has left the document by then.
	el.addEventListener(
		"dragend",
		() => {
			// A drop that was taken has already dealt with the task.
			if (session?.source !== el) return;
			setAway(false);
			session = null;
			endDrag(started);
		},
		{ once: true },
	);
}

/** Takes the dragged task out of the layout, or puts it back. It stays in the
 *  document, which the browser needs to finish the drag. */
function setAway(away: boolean): void {
	const el = session?.source;
	if (!el || el.hasAttribute(AWAY_ATTR) === away) return;
	withShift(() => el.toggleAttribute(AWAY_ATTR, away));
}

function zoneOf(el: Element): string | null {
	return (
		el.closest(`[${DRAG_ZONE_ATTR}]`)?.getAttribute(DRAG_ZONE_ATTR) ?? null
	);
}

/** The task's copy in the first of `zones` that shows it. */
function itemSelector(taskId: string, zone: string | null): string {
	const item = `[${DRAG_ITEM_ATTR}="${CSS.escape(taskId)}"]`;
	return zone === null
		? item
		: `[${DRAG_ZONE_ATTR}="${CSS.escape(zone)}"] ${item}`;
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
 * Call from a drop that leaves nothing to animate into (a sprint in the
 * sidebar): the task stays out of its old place while the move is applied,
 * instead of showing up there again for a moment.
 */
export function leaveDrop(): void {
	const drag = session;
	session = null;
	if (!drag) return;
	endDrag(drag);
	// Not on the next frame: a view can take a few to drop the task, and putting
	// it back first would bounce its neighbours. One that keeps it (all tasks,
	// or a move that changed nothing) shows it again after this.
	setTimeout(() => restore(drag.source), KEEP_AWAY_MS);
}

/** Runs `then` once a move made now is on screen. Two frames: it is rendered
 *  optimistically, just after the drop event. */
function afterRender(then: () => void): void {
	requestAnimationFrame(() => requestAnimationFrame(then));
}

/** Gives a task that is still here its place back. */
function restore(source: HTMLElement): void {
	if (source.isConnected) withShift(() => source.removeAttribute(AWAY_ATTR));
}

/**
 * Call from the drop event, before the task list changes: the dragged task
 * flies from under the pointer to wherever it ends up.
 */
export function landDrop(e: React.DragEvent): void {
	const drag = session;
	session = null;
	if (!drag) return;
	endDrag(drag);
	if (!canAnimate() || !drag.source.isConnected) {
		afterRender(() => restore(drag.source));
		return;
	}

	const left = e.clientX - drag.grabX;
	const top = e.clientY - drag.grabY;
	const ghost = document.createElement("div");
	ghost.setAttribute("aria-hidden", "true");
	ghost.style.cssText =
		`position:fixed;left:${left}px;top:${top}px;width:${drag.width}px;` +
		`height:${drag.height}px;z-index:1000;pointer-events:none;` +
		"will-change:transform";
	const { copy } = drag;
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
	// Where it was dropped, or where it came from if the drop didn't move it.
	const zones = [zoneOf(e.target as Element), drag.zone];
	hide.textContent = `${zones.map((z) => itemSelector(drag.taskId, z)).join(",")}{visibility:hidden}`;
	document.head.appendChild(hide);
	const done = () => {
		ghost.remove();
		hide.remove();
	};

	const before = measure();
	afterRender(() => {
		// Before measuring: a task moved within its column is the same element.
		drag.source.removeAttribute(AWAY_ATTR);
		const target = [...zones, null]
			.map((z) => document.querySelector(itemSelector(drag.taskId, z)))
			.find((el) => el !== null);
		for (const [el, from] of before) {
			if (el.isConnected && el !== target)
				slide(el, from, el.getBoundingClientRect());
		}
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
	});
}

export interface DragGap {
	/** The drop area the gap is in. */
	zone: string;
	/** The task the gap is before; null at the end of the area. */
	beforeId: string | null;
	height: number;
	/** The gap stands in for the dragged task. */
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
		withShift(() => {
			setGap(next);
			// The gap takes the task's place in the same movement.
			if (next?.lifted) session?.source.setAttribute(AWAY_ATTR, "");
		});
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
				// Its sorting puts it back where it was.
				setAway(false);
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
	};
}

/** For every task wrapper: hides it while it is out of the layout. */
export const DRAG_ITEM_CLASS =
	"data-drag-away:pointer-events-none data-drag-away:absolute data-drag-away:opacity-0";
/** For what follows a task's wrapper and belongs to it (its subtasks). */
export const DRAG_FOLLOWER_CLASS =
	"[[data-drag-away]+&]:pointer-events-none [[data-drag-away]+&]:absolute [[data-drag-away]+&]:opacity-0";
