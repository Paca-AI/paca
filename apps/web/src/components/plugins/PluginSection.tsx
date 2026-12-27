import type { ReactNode } from "react";

/** A titled card, as on the Settings page. */
export function PluginSection({
	title,
	description,
	children,
}: {
	title?: string;
	description?: string;
	children: ReactNode;
}) {
	return (
		<section className="rounded-xl border border-border/60 bg-card p-6">
			{title && (
				<h3 className="font-[Syne] text-base font-semibold">{title}</h3>
			)}
			{description && (
				<p className="mt-0.5 text-sm text-muted-foreground">{description}</p>
			)}
			<div className={title ? "mt-4" : undefined}>{children}</div>
		</section>
	);
}
