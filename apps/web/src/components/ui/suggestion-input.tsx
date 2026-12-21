import {
	Combobox,
	ComboboxContent,
	ComboboxInput,
	ComboboxItem,
	ComboboxList,
} from "@/components/ui/combobox";

type SuggestionInputProps = Omit<
	React.ComponentProps<typeof ComboboxInput>,
	"value" | "onChange"
> & {
	suggestions: readonly string[];
	value: string;
	onValueChange: (value: string) => void;
};

/** A text input with a dropdown of suggestions. Unlike a select, any typed text
 *  is kept, whether or not it is one of the suggestions. */
export function SuggestionInput({
	suggestions,
	value,
	onValueChange,
	disabled,
	...props
}: SuggestionInputProps) {
	const query = value.trim().toLowerCase();
	// A full match lists everything, so a chosen value can be swapped for another.
	const matches = suggestions.includes(value)
		? suggestions
		: suggestions.filter((s) => s.toLowerCase().includes(query));

	return (
		// The typed text is also the selected value, so Base UI never reverts the
		// input to an earlier pick when the popup closes.
		<Combobox
			items={suggestions}
			filteredItems={matches}
			value={value || null}
			inputValue={value}
			onValueChange={(next: string | null) => onValueChange(next ?? "")}
			onInputValueChange={onValueChange}
			disabled={disabled}
		>
			<ComboboxInput disabled={disabled} {...props} />
			{/* Nothing to suggest: show no popup rather than an empty box. */}
			<ComboboxContent className="data-empty:hidden">
				<ComboboxList>
					{(item: string) => (
						<ComboboxItem key={item} value={item}>
							{item}
						</ComboboxItem>
					)}
				</ComboboxList>
			</ComboboxContent>
		</Combobox>
	);
}
