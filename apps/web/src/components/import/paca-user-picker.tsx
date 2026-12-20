import { useInfiniteQuery } from "@tanstack/react-query";
import { Check, ChevronDown, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import { Spinner } from "@/components/ui/spinner";
import { usersInfiniteQueryOptions } from "@/lib/admin-api";
import { createLoadMoreScrollHandler } from "@/lib/scroll-pagination";
import { cn } from "@/lib/utils";
import type { ChosenUser } from "./jira-import-state";

/**
 * Chooses the Paca user a Jira person is. It lists users through the admin
 * user list, so it is only shown to callers with users:read. `allowNone`
 * offers "No one": a person the import matches by email can't be unmatched,
 * since the import would match them again.
 */
export function PacaUserPicker({
	label,
	value,
	onChange,
	allowNone,
}: {
	/** The Jira person's name, for the trigger's accessible name. */
	label: string;
	value: ChosenUser | null;
	onChange: (user: ChosenUser | null) => void;
	allowNone: boolean;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const [search, setSearch] = useState("");
	const { data, isLoading, hasNextPage, isFetchingNextPage, fetchNextPage } =
		useInfiniteQuery({
			...usersInfiniteQueryOptions(search.trim()),
			enabled: open,
		});
	const users = useMemo(
		() => data?.pages.flatMap((p) => p.items) ?? [],
		[data],
	);
	const onScroll = createLoadMoreScrollHandler({
		hasMore: hasNextPage,
		isLoadingMore: isFetchingNextPage,
		onLoadMore: () => void fetchNextPage(),
	});

	const choose = (user: ChosenUser | null) => {
		onChange(user);
		setOpen(false);
		setSearch("");
	};

	return (
		<Popover open={open} onOpenChange={setOpen}>
			<PopoverTrigger
				type="button"
				aria-label={t("import.people.chooseFor", { name: label })}
				className={cn(
					"flex h-8 w-full items-center justify-between gap-2 rounded-lg border border-border/60 bg-background px-2.5 text-left text-sm transition-colors hover:bg-muted/40",
					!value && "text-muted-foreground",
				)}
			>
				<span className="truncate">
					{value ? value.name : t("import.people.notMatched")}
				</span>
				<ChevronDown className="size-3.5 shrink-0 opacity-60" />
			</PopoverTrigger>
			<PopoverContent
				className="w-64 p-0 rounded-xl border border-border/60 shadow-lg"
				align="start"
			>
				<div className="flex items-center gap-2 border-b border-border/50 px-3 py-2">
					<Search className="size-3.5 shrink-0 text-muted-foreground" />
					<input
						className="flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
						placeholder={t("import.people.searchPlaceholder")}
						aria-label={t("import.people.searchPlaceholder")}
						value={search}
						onChange={(e) => setSearch(e.target.value)}
					/>
				</div>
				<div className="max-h-60 overflow-y-auto p-1" onScroll={onScroll}>
					{allowNone ? (
						<PickerRow
							selected={!value}
							onSelect={() => choose(null)}
							label={t("import.people.nobody")}
						/>
					) : null}
					{users.map((u) => {
						const name = u.full_name || u.username;
						return (
							<PickerRow
								key={u.id}
								selected={value?.id === u.id}
								onSelect={() => choose({ id: u.id, name })}
								label={name}
								hint={u.full_name ? `@${u.username}` : undefined}
							/>
						);
					})}
					{isLoading || isFetchingNextPage ? (
						<div className="flex justify-center py-2">
							<Spinner className="size-4" />
						</div>
					) : users.length === 0 ? (
						<p className="px-3 py-2 text-xs text-muted-foreground">
							{t("import.people.noResults")}
						</p>
					) : null}
				</div>
			</PopoverContent>
		</Popover>
	);
}

function PickerRow({
	selected,
	onSelect,
	label,
	hint,
}: {
	selected: boolean;
	onSelect: () => void;
	label: string;
	hint?: string;
}) {
	return (
		<button
			type="button"
			className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-sm hover:bg-muted/60"
			onClick={onSelect}
		>
			<span className="flex-1 truncate text-left">
				{label}
				{hint ? (
					<span className="ml-1.5 text-xs text-muted-foreground">{hint}</span>
				) : null}
			</span>
			{selected ? <Check className="size-3.5 text-primary" /> : null}
		</button>
	);
}
