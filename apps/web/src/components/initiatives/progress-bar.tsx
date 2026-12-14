import { cn } from "@/lib/utils";
import { percent } from "./initiative-meta";

/** Lime is the outcome being moved; ink is the work done to move it. */
export type Measure = "outcome" | "work" | "time";

const FILL: Record<Measure, string> = {
	outcome: "bg-primary",
	work: "bg-foreground/70",
	time: "bg-muted-foreground/35",
};

/** One measure on the shared 0 to 100% scale. `today` marks how much of the
 *  date window has passed, so a fill that stops short of it is behind. */
export function ProgressBar({
	ratio,
	label,
	measure,
	today = null,
	className,
}: {
	ratio: number | null;
	label: string;
	measure: Measure;
	today?: number | null;
	className?: string;
}) {
	const width = ratio === null ? 0 : Math.min(100, Math.max(0, percent(ratio)));
	return (
		<div
			{...(ratio === null
				? { "aria-hidden": true }
				: {
						role: "progressbar",
						"aria-label": label,
						"aria-valuemin": 0,
						"aria-valuemax": 100,
						"aria-valuenow": width,
						"aria-valuetext": `${percent(ratio)}%`,
					})}
			className={cn("relative h-2 min-w-12", className)}
		>
			{ratio === null ? (
				// Nothing to measure: a hairline, and no today line to be behind.
				<div className="absolute inset-x-0 top-1/2 h-px bg-border/60" />
			) : (
				<div className="absolute inset-0 overflow-hidden rounded-sm bg-muted-foreground/15">
					<div
						className={cn(
							"h-full transition-[width] duration-500 motion-reduce:transition-none",
							FILL[measure],
						)}
						style={{ width: `${width}%` }}
					/>
				</div>
			)}
			{today !== null && ratio !== null && (
				<span
					aria-hidden
					data-today
					className="absolute -inset-y-1 w-0.5 -translate-x-1/2 bg-foreground"
					style={{ left: `${percent(today)}%` }}
				/>
			)}
		</div>
	);
}
