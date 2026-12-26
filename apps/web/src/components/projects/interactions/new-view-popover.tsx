import {
	CalendarDays,
	ChartGantt,
	KanbanSquare,
	List,
	NotebookPen,
	Plus,
	Puzzle,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import type { ViewLayout } from "@/lib/interaction-api";
import type { PluginRegistration } from "@/lib/plugin-api";
import { cn } from "@/lib/utils";

interface NewViewPopoverProps {
	onSubmit: (
		name: string,
		layout: ViewLayout,
		pluginRegistration?: PluginRegistration,
	) => Promise<unknown>;
	isPending?: boolean;
	pluginRegistrations?: PluginRegistration[];
}

type LayoutOption =
	| { type: "builtin"; layout: ViewLayout }
	| { type: "plugin"; registration: PluginRegistration };

const builtinLayouts: ViewLayout[] = [
	"Board",
	"Table",
	"Gantt",
	"Calendar",
	"Note",
];

const layoutIcon = (l: ViewLayout) => {
	if (l === "Board") return <KanbanSquare className="size-3.5" />;
	if (l === "Gantt") return <ChartGantt className="size-3.5" />;
	if (l === "Note") return <NotebookPen className="size-3.5" />;
	if (l === "Calendar") return <CalendarDays className="size-3.5" />;
	return <List className="size-3.5" />;
};

const LAYOUT_LABEL_KEYS = {
	Board: "layout.newViewPopover.layouts.board",
	Table: "layout.newViewPopover.layouts.table",
	Gantt: "layout.newViewPopover.layouts.gantt",
	Plugin: "layout.newViewPopover.layouts.plugin",
	Note: "layout.newViewPopover.layouts.note",
	Calendar: "layout.newViewPopover.layouts.calendar",
} as const satisfies Record<ViewLayout, string>;

export function NewViewPopover({
	onSubmit,
	isPending,
	pluginRegistrations = [],
}: NewViewPopoverProps) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const [name, setName] = useState("");
	const [selected, setSelected] = useState<LayoutOption>({
		type: "builtin",
		layout: "Board",
	});

	const activeLabel =
		selected.type === "builtin"
			? t(LAYOUT_LABEL_KEYS[selected.layout])
			: // The selection outlives a language switch, its label must not.
				(pluginRegistrations.find(
					(reg) =>
						reg.pluginId === selected.registration.pluginId &&
						reg.component === selected.registration.component,
				)?.label ?? selected.registration.label);

	const submit = async () => {
		if (selected.type === "builtin") {
			await onSubmit(
				name || t("layout.newViewPopover.defaultName", { layout: activeLabel }),
				selected.layout,
			);
		} else {
			await onSubmit(
				name || t("layout.newViewPopover.defaultName", { layout: activeLabel }),
				"Plugin",
				selected.registration,
			);
		}
		setName("");
		setOpen(false);
	};

	return (
		<Popover open={open} onOpenChange={setOpen}>
			<PopoverTrigger
				render={
					<button
						type="button"
						aria-label={t("layout.newViewPopover.addViewAriaLabel")}
						className="flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-muted-foreground hover:text-foreground hover:bg-muted/60 transition-all duration-150"
					/>
				}
			>
				<Plus className="size-3.5" />
				<span className="hidden sm:inline">
					{t("layout.newViewPopover.addView")}
				</span>
			</PopoverTrigger>
			<PopoverContent
				side="bottom"
				align="end"
				className="w-72 p-0 gap-0 rounded-xl border border-border/60 shadow-lg"
				sideOffset={6}
			>
				<div className="px-3 py-2.5 border-b border-border/50">
					<p className="text-xs font-semibold uppercase tracking-[0.08em] text-muted-foreground">
						{t("layout.newViewPopover.title")}
					</p>
				</div>
				<div className="p-3 flex flex-col gap-3">
					<div className="flex flex-col gap-1.5">
						<label
							htmlFor="new-view-name"
							className="text-xs font-medium text-muted-foreground"
						>
							{t("layout.newViewPopover.viewNameLabel")}
						</label>
						<input
							id="new-view-name"
							value={name}
							onChange={(e) => setName(e.target.value)}
							onKeyDown={(e) => e.key === "Enter" && submit()}
							placeholder={t("layout.newViewPopover.defaultName", {
								layout: activeLabel,
							})}
							className="w-full rounded-lg border border-border/50 bg-muted/15 px-3 py-2 text-sm font-medium outline-none focus:border-primary/40 focus:ring-2 focus:ring-primary/15 placeholder:text-muted-foreground/90 transition-all duration-150"
						/>
					</div>
					<div className="flex flex-col gap-1.5">
						<p className="text-xs font-medium text-muted-foreground">
							{t("layout.newViewPopover.layoutLabel")}
						</p>
						<div className="flex flex-wrap gap-2">
							{builtinLayouts.map((l) => {
								const isActive =
									selected.type === "builtin" && selected.layout === l;
								return (
									<button
										key={l}
										type="button"
										onClick={() => setSelected({ type: "builtin", layout: l })}
										className={cn(
											"flex items-center justify-center gap-1.5 rounded-lg border px-3 py-2 text-xs font-medium transition-all duration-150",
											isActive
												? "border-primary/40 bg-primary/8 text-primary"
												: "border-border/50 text-muted-foreground hover:text-foreground hover:border-border/60",
										)}
									>
										{layoutIcon(l)}
										{t(LAYOUT_LABEL_KEYS[l])}
									</button>
								);
							})}
							{pluginRegistrations.map((reg) => {
								const key = `${reg.pluginId}:${reg.component}`;
								const isActive =
									selected.type === "plugin" &&
									`${selected.registration.pluginId}:${selected.registration.component}` ===
										key;
								return (
									<button
										key={key}
										type="button"
										onClick={() =>
											setSelected({ type: "plugin", registration: reg })
										}
										className={cn(
											"flex items-center justify-center gap-1.5 rounded-lg border px-3 py-2 text-xs font-medium transition-all duration-150",
											isActive
												? "border-primary/40 bg-primary/8 text-primary"
												: "border-border/50 text-muted-foreground hover:text-foreground hover:border-border/60",
										)}
									>
										<Puzzle className="size-3.5" />
										{reg.label}
									</button>
								);
							})}
						</div>
					</div>
					<button
						type="button"
						onClick={submit}
						disabled={isPending}
						className="w-full rounded-lg bg-primary py-2 text-sm font-semibold text-primary-foreground hover:bg-primary/90 shadow-sm disabled:opacity-40 transition-all duration-150"
					>
						{isPending
							? t("layout.newViewPopover.creating")
							: t("layout.newViewPopover.createView")}
					</button>
				</div>
			</PopoverContent>
		</Popover>
	);
}
