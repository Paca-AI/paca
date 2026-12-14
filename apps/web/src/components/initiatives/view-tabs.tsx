import { cn } from "@/lib/utils";

/** The tab bar Paca's views switch with. */
export function ViewTabs<T extends string>({
	label,
	value,
	options,
	onChange,
}: {
	label: string;
	value: T;
	options: { value: T; label: string; icon: React.ReactNode }[];
	onChange: (value: T) => void;
}) {
	return (
		<fieldset aria-label={label} className="m-0 flex items-center gap-0.5 p-0">
			{options.map((o) => (
				<button
					key={o.value}
					type="button"
					aria-pressed={value === o.value}
					onClick={() => onChange(o.value)}
					className={cn(
						"-mb-px flex items-center gap-1.5 border-b-2 px-2.5 py-2.5 text-xs font-medium",
						value === o.value
							? "border-primary text-primary"
							: "border-transparent text-muted-foreground hover:text-foreground",
					)}
				>
					{o.icon}
					{o.label}
				</button>
			))}
		</fieldset>
	);
}
