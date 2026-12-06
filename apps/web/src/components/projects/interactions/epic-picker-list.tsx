import { Layers, Search } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Spinner } from "@/components/ui/spinner";
import type { UseEpicSearchResult } from "./use-epic-search";
import { createEpicScrollHandler, type EpicsPagination } from "./view-utils";

/** The icon an epic row carries, in the epic accent color. */
export function EpicIcon() {
	return <Layers className="size-3.5 mr-2 shrink-0 text-violet-500/80" />;
}

/**
 * The body of an epic dropdown: a search box backed by a server-side search
 * (`useEpicSearch`) over a scrolling list that loads further pages as it
 * nears the bottom. It is shared by the task detail's epic field and the
 * quick filter, so both look and behave the same; the caller supplies the
 * rows (`children`) and what picking one does.
 */
export function EpicPickerList({
	search,
	pagination,
	isEmpty,
	children,
}: {
	search: UseEpicSearchResult;
	/** The pagination of the list shown when not searching. */
	pagination?: EpicsPagination;
	/** Whether there are no rows to show (the empty message takes their place). */
	isEmpty: boolean;
	children: ReactNode;
}) {
	const { t } = useTranslation("projects");
	const searching = search.isSearching;
	const activePagination = searching ? search.pagination : pagination;

	return (
		<>
			<div className="px-1 pb-1">
				<div className="relative">
					<Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground/90" />
					<input
						type="text"
						value={search.search}
						onChange={(e) => search.setSearch(e.target.value)}
						onKeyDown={(e) => {
							// Let Escape still close the menu; swallow everything
							// else so typing doesn't trigger the menu's own arrow-key
							// navigation / type-ahead item selection.
							if (e.key !== "Escape") e.stopPropagation();
						}}
						placeholder={t("epicPicker.searchPlaceholder")}
						className="w-full rounded-lg border border-border/50 bg-muted/25 py-1.5 pr-2 pl-8 text-sm placeholder:text-muted-foreground/90 transition-all duration-150 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20"
					/>
				</div>
			</div>
			<div
				className="max-h-56 overflow-y-auto"
				onScroll={createEpicScrollHandler(activePagination)}
			>
				{searching && search.isLoading ? (
					<div className="flex items-center justify-center py-4">
						<Spinner aria-hidden="true" className="text-muted-foreground/90" />
					</div>
				) : (
					<>
						{children}
						{isEmpty && (
							<p className="px-2 py-4 text-center text-xs text-muted-foreground/90">
								{searching
									? t("epicPicker.noEpicsFound")
									: t("epicPicker.noEpicsYet")}
							</p>
						)}
					</>
				)}
				{activePagination?.isLoadingMore && (
					<div className="flex items-center justify-center gap-1.5 py-2 text-xs text-muted-foreground/90">
						<Spinner aria-hidden="true" className="size-3" />
						{t("epicPicker.loadingMore")}
					</div>
				)}
			</div>
		</>
	);
}
