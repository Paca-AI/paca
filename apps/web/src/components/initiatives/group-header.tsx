import { ChevronDown, ChevronRight } from "lucide-react";

/** Column headings, as a table view writes them. */
export const COLUMN_HEADING =
	"text-xs font-bold uppercase tracking-[0.08em] text-muted-foreground/90";

/** The collapsible heading of one group of rows: name, then whatever the
 *  group counts or offers. */
export function GroupHeader({
	name,
	color,
	open,
	onToggle,
	children,
}: {
	name: string;
	color?: string;
	open: boolean;
	onToggle: () => void;
	children?: React.ReactNode;
}) {
	return (
		<div className="flex items-center gap-3 px-4 py-2.5">
			<h3 className="min-w-0 flex-1">
				<button
					type="button"
					aria-expanded={open}
					onClick={onToggle}
					className="flex w-full items-center gap-2.5 text-left"
				>
					{open ? (
						<ChevronDown className="size-3.5 shrink-0 text-muted-foreground/90" />
					) : (
						<ChevronRight className="size-3.5 shrink-0 text-muted-foreground/90" />
					)}
					{color && (
						<span
							aria-hidden
							className="size-1.75 shrink-0 rounded-full"
							style={{ background: color }}
						/>
					)}
					<span className="truncate text-xs font-bold uppercase tracking-[0.08em] text-foreground/80">
						{name}
					</span>
				</button>
			</h3>
			{children}
		</div>
	);
}

export function CountBadge({ children }: { children: React.ReactNode }) {
	return (
		<span className="shrink-0 rounded-full bg-muted/60 px-2 py-0.5 text-xs font-bold tabular-nums text-muted-foreground">
			{children}
		</span>
	);
}
