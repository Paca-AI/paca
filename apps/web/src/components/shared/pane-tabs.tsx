// Optional tabs for the shared activity pane.
//
// `ActivityPane` renders `PaneTabList` in its header and `PaneTabBody` around
// its content. Without a `PaneTabsProvider` above the pane both only render
// their children, so such a pane (docs) is unchanged.
//
// Inactive panels stay laid out from `lg` up and are only made invisible:
// `display: none` would drop scroll positions and break the timeline's
// scroll-to-newest while it is hidden. Below `lg` the panels have no scroll of
// their own and stack in the page, so there they are taken out of the flow.
import {
	createContext,
	type ReactNode,
	useContext,
	useId,
	useLayoutEffect,
	useRef,
	useState,
} from "react";
import { useTranslation } from "react-i18next";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { cn } from "@/lib/utils";

export interface PaneTab {
	id: string;
	label: string;
	content: ReactNode;
}

interface PaneTabsState {
	tabs: PaneTab[];
	/** The open extra tab, or null for Activity. */
	activeId: string | null;
	/** Extra tabs opened so far; their content stays mounted. */
	openedIds: string[];
	/** Height of the Activity panel when it was left. */
	activityHeight: number;
	select: (id: string | null) => void;
	domId: string;
}

const PaneTabsContext = createContext<PaneTabsState | null>(null);

// Activity is the empty value, so it cannot clash with a tab id.
const ACTIVITY_VALUE = "";

export function PaneTabsProvider({
	tabs,
	resetKey,
	children,
}: {
	tabs: PaneTab[];
	/** Changing it goes back to Activity and unmounts the opened tabs. */
	resetKey: string;
	children: ReactNode;
}) {
	const domId = useId();
	const [stored, setStored] = useState({
		resetKey,
		activeId: null as string | null,
		openedIds: [] as string[],
		activityHeight: 0,
	});

	// Adjusted while rendering, not in an effect, so another task's tab is never
	// shown even for one frame.
	let current = stored;
	if (stored.resetKey !== resetKey) {
		current = { resetKey, activeId: null, openedIds: [], activityHeight: 0 };
		setStored(current);
	}

	// Forget a tab whose plugin was disabled or hidden meanwhile. If it comes
	// back, it must not open by itself while the user is in Activity.
	const isListed = (id: string | null) => tabs.some((tab) => tab.id === id);
	if (!current.openedIds.every(isListed)) {
		current = {
			...current,
			activeId: isListed(current.activeId) ? current.activeId : null,
			openedIds: current.openedIds.filter(isListed),
		};
		setStored(current);
	}

	const { activeId, openedIds, activityHeight } = current;
	const select = (id: string | null) => {
		const height = document.getElementById(
			panelDomId(domId, ACTIVITY_VALUE),
		)?.offsetHeight;
		setStored((prev) => ({
			...prev,
			activeId: id,
			activityHeight: activeId === null ? (height ?? 0) : prev.activityHeight,
			openedIds:
				id === null || prev.openedIds.includes(id)
					? prev.openedIds
					: [...prev.openedIds, id],
		}));
	};

	return (
		<PaneTabsContext.Provider
			value={{ tabs, activeId, openedIds, activityHeight, select, domId }}
		>
			{children}
		</PaneTabsContext.Provider>
	);
}

/** Whether a tab other than Activity is open. */
export function useIsExtraPaneTabOpen(): boolean {
	return !!useContext(PaneTabsContext)?.activeId;
}

// The comment box can finish loading after the first scroll to the newest entry
// and leave the timeline a little short of its end.
const NEAR_END_PX = 32;

/**
 * Keeps the timeline at its newest entry when its height changes, as it does
 * when tabs arrive after it and make the header taller. Does nothing without
 * tabs.
 */
export function useKeepTimelineAtEnd(getViewport: () => HTMLElement | null) {
	const hasTabs = !!useContext(PaneTabsContext)?.tabs.length;
	const lastHeight = useRef<number | null>(null);

	// biome-ignore lint/correctness/useExhaustiveDependencies: the viewport is the same element while mounted
	useLayoutEffect(() => {
		const viewport = getViewport();
		if (!viewport || !("ResizeObserver" in window)) return;
		const observer = new ResizeObserver(() => {
			const { clientHeight, scrollHeight, scrollTop } = viewport;
			const before = lastHeight.current;
			lastHeight.current = clientHeight;
			if (!hasTabs || before === null || before === clientHeight) return;
			if (scrollHeight - before - scrollTop <= NEAR_END_PX) {
				viewport.scrollTop = scrollHeight;
			}
		});
		observer.observe(viewport);
		return () => observer.disconnect();
	}, [hasTabs]);
}

const tabDomId = (domId: string, id: string) => `${domId}-tab-${id}`;
const panelDomId = (domId: string, id: string) => `${domId}-panel-${id}`;

const TRIGGER_CLASS =
	"h-7 max-w-full flex-none rounded-none border-0 px-0 text-xs font-semibold uppercase tracking-wide text-muted-foreground dark:data-active:text-foreground group-data-horizontal/tabs:after:bottom-0";

/** The pane's title (`children`), or the tab list when there are extra tabs. */
export function PaneTabList({ children }: { children: ReactNode }) {
	const { t } = useTranslation("shared");
	const pane = useContext(PaneTabsContext);
	if (!pane || pane.tabs.length === 0) return children;

	const items = [
		{ id: ACTIVITY_VALUE, label: t("activityPane.title") },
		...pane.tabs,
	];
	return (
		<Tabs
			className="min-w-0 max-w-full"
			value={pane.activeId ?? ACTIVITY_VALUE}
			onValueChange={(id) => pane.select(id === ACTIVITY_VALUE ? null : id)}
		>
			<TabsList
				variant="line"
				className="max-w-full flex-wrap justify-start gap-x-4 gap-y-1 p-0 group-data-horizontal/tabs:h-auto"
			>
				{items.map(({ id, label }) => (
					<TabsTrigger
						key={id}
						value={id}
						id={tabDomId(pane.domId, id)}
						aria-controls={panelDomId(pane.domId, id)}
						title={label}
						className={TRIGGER_CLASS}
					>
						<span className="truncate">{label}</span>
					</TabsTrigger>
				))}
			</TabsList>
		</Tabs>
	);
}

const INACTIVE_CLASS = "max-lg:hidden lg:invisible lg:opacity-0";

/** The pane's own content (`children`) plus one panel per extra tab. */
export function PaneTabBody({ children }: { children: ReactNode }) {
	const pane = useContext(PaneTabsContext);
	if (!pane) return children;

	const { tabs, activeId, openedIds, activityHeight, domId } = pane;
	// The wrappers are there without tabs too: adding them when the first tab
	// appears would remount the timeline and the comment box.
	const activityPanelProps =
		tabs.length > 0
			? {
					role: "tabpanel",
					id: panelDomId(domId, ACTIVITY_VALUE),
					"aria-labelledby": tabDomId(domId, ACTIVITY_VALUE),
				}
			: {};
	return (
		<div className="relative flex flex-col lg:min-h-0 lg:flex-1">
			<div
				{...activityPanelProps}
				inert={activeId !== null}
				className={cn(
					"flex flex-col lg:min-h-0 lg:flex-1",
					activeId !== null && INACTIVE_CLASS,
				)}
				// The header gets lower without the filter. A timeline growing with it
				// would no longer be at its newest entry when it is shown again.
				style={
					activeId !== null
						? { flex: "none", height: activityHeight }
						: undefined
				}
			>
				{children}
			</div>
			{tabs.map(({ id, content }) => (
				<div
					key={id}
					role="tabpanel"
					id={panelDomId(domId, id)}
					aria-labelledby={tabDomId(domId, id)}
					inert={activeId !== id}
					className={cn(
						// `isolate` keeps the content's z-indexes below the resize handle.
						"isolate lg:absolute lg:inset-0 lg:overflow-y-auto",
						activeId !== id && INACTIVE_CLASS,
					)}
				>
					{openedIds.includes(id) && content}
				</div>
			))}
		</div>
	);
}
