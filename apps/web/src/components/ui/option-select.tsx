import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";

export interface SelectOption {
	value: string;
	label: string;
	disabled?: boolean;
}

type OptionSelectProps = Omit<
	React.ComponentProps<typeof SelectTrigger>,
	"value" | "onChange" | "children"
> & {
	options: readonly SelectOption[];
	value: string;
	onValueChange: (value: string) => void;
	/** Shown while `value` matches no option. */
	placeholder?: string;
};

/** A single-choice dropdown over a flat list of options. Compose the parts in
 *  `ui/select` directly when the items need more than a text label. */
export function OptionSelect({
	options,
	value,
	onValueChange,
	placeholder,
	disabled,
	className,
	...props
}: OptionSelectProps) {
	return (
		<Select
			items={options}
			// null is Base UI's "nothing selected", which shows the placeholder.
			value={options.some((o) => o.value === value) ? value : null}
			disabled={disabled}
			onValueChange={(next) => {
				if (next !== null) onValueChange(next);
			}}
		>
			<SelectTrigger className={cn("min-w-0", className)} {...props}>
				<SelectValue placeholder={placeholder} />
			</SelectTrigger>
			{/* Grow past a narrow trigger rather than clipping long labels. */}
			<SelectContent className="w-auto min-w-(--anchor-width)">
				{options.map((o) => (
					<SelectItem key={o.value} value={o.value} disabled={o.disabled}>
						{o.label}
					</SelectItem>
				))}
			</SelectContent>
		</Select>
	);
}
