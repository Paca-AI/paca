import { useQuery } from "@tanstack/react-query";
import { projectTagsQueryOptions } from "@/lib/interaction-api";

const MAX_SUGGESTIONS = 50;

/**
 * The project's existing tags, narrowed by what has been typed, as a clickable
 * list — so people pick a tag already in use instead of retyping (and
 * mistyping) it. Tags in `selected` are left out. Renders nothing while loading,
 * on error, or when nothing matches; typing a brand-new tag still works.
 */
export function TagSuggestions({
	projectId,
	selected,
	query,
	onPick,
}: {
	projectId?: string;
	selected: string[];
	query: string;
	onPick: (tag: string) => void;
}) {
	const { data: all = [] } = useQuery({
		...projectTagsQueryOptions(projectId ?? ""),
		enabled: !!projectId,
	});
	const needle = query.trim().toLowerCase();
	const matches = all
		.filter((tag) => !selected.includes(tag))
		.filter((tag) => !needle || tag.toLowerCase().includes(needle))
		.slice(0, MAX_SUGGESTIONS);
	if (matches.length === 0) return null;
	return (
		<ul className="mt-2 flex max-h-40 flex-col overflow-y-auto">
			{matches.map((tag) => (
				<li key={tag}>
					<button
						type="button"
						onClick={() => onPick(tag)}
						className="w-full truncate rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted"
					>
						{tag}
					</button>
				</li>
			))}
		</ul>
	);
}
