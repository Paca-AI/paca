// The chips and pills Paca edits values with: a filter chip above a view and a
// property pill on a detail page, both opening the same menu.

import {
	keepPreviousData,
	useInfiniteQuery,
	useQuery,
} from "@tanstack/react-query";
import { Check, ChevronDown, Flag, UserRound } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
	getImportanceBucket,
	IMPORTANCE_BUCKET_VALUES,
	PRIORITY_LEVELS,
} from "@/components/projects/interactions/priority";
import { SearchableList } from "@/components/projects/interactions/task-detail/property-field/searchable-list";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import { usePermissions } from "@/hooks/use-permissions";
import { usersInfiniteQueryOptions } from "@/lib/admin-api";
import { currentUserQueryOptions } from "@/lib/auth-api";
import {
	INITIATIVE_STATUSES,
	type Initiative,
	type InitiativeStatus,
} from "@/lib/initiative-api";
import { cn } from "@/lib/utils";
import { STATUS_COLORS, STATUS_LABEL_KEYS } from "./initiative-meta";

export const PILL =
	"inline-flex max-w-full items-center gap-1.5 rounded-full border border-border/50 bg-muted/30 px-3 py-1 text-sm font-semibold text-muted-foreground";

export interface MenuOption {
	value: string;
	label: string;
	mark?: React.ReactNode;
}

export function Dot({ color }: { color: string }) {
	return (
		<span
			aria-hidden
			className="size-1.75 shrink-0 rounded-full"
			style={{ background: color }}
		/>
	);
}

/** One choice out of a few. `chip` sits in a view's filter bar and names the
 *  filter; `pill` shows the value of a property. */
export function PickMenu({
	label,
	value,
	options,
	onChange,
	variant = "pill",
	disabled,
}: {
	label: string;
	value: string;
	options: MenuOption[];
	onChange?: (value: string) => void;
	variant?: "pill" | "chip";
	disabled?: boolean;
}) {
	const selected = options.find((o) => o.value === value);
	const content = (
		<>
			{selected?.mark}
			<span className="truncate">{selected?.label}</span>
		</>
	);
	if (!onChange) return <span className={PILL}>{content}</span>;
	// A filter left on its first option ("All …") is not narrowing anything.
	const narrowing = value !== "";
	return (
		<DropdownMenu>
			<DropdownMenuTrigger
				aria-label={label}
				disabled={disabled}
				className={
					variant === "pill"
						? cn(PILL, "cursor-pointer hover:bg-muted/50")
						: cn(
								"flex items-center gap-1 rounded-md border px-2 py-1 text-xs font-medium",
								narrowing
									? "border-primary/40 bg-primary/5 text-foreground"
									: "border-border/50 text-muted-foreground hover:bg-muted/60 hover:text-foreground",
							)
				}
			>
				{variant === "chip" ? (
					<>
						{narrowing ? selected?.label : label}
						<ChevronDown className="size-3" />
					</>
				) : (
					content
				)}
			</DropdownMenuTrigger>
			<DropdownMenuContent align="start" className="w-48">
				{options.map((o) => (
					<DropdownMenuItem key={o.value} onClick={() => onChange(o.value)}>
						{o.mark && <span className="mr-2 flex">{o.mark}</span>}
						<span className="truncate">{o.label}</span>
						{o.value === value && (
							<Check className="ml-auto size-3.5 text-primary" />
						)}
					</DropdownMenuItem>
				))}
			</DropdownMenuContent>
		</DropdownMenu>
	);
}

export function useStatusOptions(): MenuOption[] {
	const { t } = useTranslation("initiatives");
	return INITIATIVE_STATUSES.map((s) => ({
		value: s,
		label: t(STATUS_LABEL_KEYS[s]),
		mark: <Dot color={STATUS_COLORS[s]} />,
	}));
}

export function StatusPill({
	value,
	onChange,
	disabled,
}: {
	value: InitiativeStatus;
	onChange?: (status: InitiativeStatus) => void;
	disabled?: boolean;
}) {
	const { t } = useTranslation("initiatives");
	return (
		<PickMenu
			label={t("fields.status")}
			value={value}
			options={useStatusOptions()}
			onChange={onChange && ((v) => onChange(v as InitiativeStatus))}
			disabled={disabled}
		/>
	);
}

/** The same five levels, stored as the same numbers, as a task's importance. */
export function ImportancePill({
	value,
	onChange,
	disabled,
	emptyLabel,
}: {
	value: number;
	onChange?: (importance: number) => void;
	disabled?: boolean;
	/** What an unset importance reads as where no label stands beside it. */
	emptyLabel?: string;
}) {
	const { t } = useTranslation("projects");
	return (
		<PickMenu
			label={t("taskDetail.properties.importance")}
			value={String(getImportanceBucket(value))}
			options={PRIORITY_LEVELS.map((p) => ({
				value: String(p.value),
				label: (p.value === 0 && emptyLabel) || t(p.labelKey),
				mark:
					p.value === 0 ? (
						<Flag aria-hidden className="size-3.5" />
					) : (
						<Dot color={p.color} />
					),
			}))}
			onChange={
				onChange && ((v) => onChange(IMPORTANCE_BUCKET_VALUES[Number(v)] ?? 0))
			}
			disabled={disabled}
		/>
	);
}

/** Only someone who may list users searches among them; others can take the
 *  initiative themselves or keep its owner. */
export function OwnerPill({
	value,
	owner,
	onChange,
	disabled,
}: {
	value: string;
	owner?: Initiative["owner"];
	onChange?: (ownerId: string) => void;
	disabled?: boolean;
}) {
	const { t } = useTranslation("initiatives");
	const { hasPermission } = usePermissions();
	const canSearch = hasPermission("users:read");
	const [open, setOpen] = useState(false);
	const [query, setQuery] = useState("");
	const [search, setSearch] = useState("");
	const applySearch = useDebouncedCallback(setSearch, 250);
	const users = useInfiniteQuery({
		...usersInfiniteQueryOptions(search),
		enabled: open && canSearch,
		placeholderData: keepPreviousData,
	});
	const { data: me } = useQuery(currentUserQueryOptions);
	// The name picked in this dialog, for a user a later search no longer lists.
	const [picked, setPicked] = useState<{ id: string; name: string }>();

	const names = new Map<string, string>();
	if (owner) names.set(owner.id, owner.name);
	if (me) names.set(me.id, me.full_name || me.username);
	const found = users.data?.pages.flatMap((p) => p.items) ?? [];
	for (const user of found) {
		names.set(user.id, user.full_name || user.username);
	}
	const selected = value
		? (names.get(value) ?? (picked?.id === value ? picked.name : ""))
		: "";

	const mark = selected ? (
		<EntityAvatar name={selected} size="xs" />
	) : (
		<UserRound aria-hidden className="size-3.5" />
	);
	const content = (
		<>
			{mark}
			<span className="truncate">{selected || t("fields.noOwner")}</span>
		</>
	);
	if (!onChange) return <span className={PILL}>{content}</span>;

	// While searching, the server's matches; otherwise the ones at hand first.
	const ids = search ? found.map((u) => u.id) : [...names.keys()];
	const item = (id: string, name: string, avatar: React.ReactNode) => ({
		key: id || "none",
		label: name,
		selected: id === value,
		content: (
			<>
				{avatar}
				<span className="min-w-0 flex-1 truncate text-left">{name}</span>
			</>
		),
		onSelect: () => {
			setPicked({ id, name });
			setOpen(false);
			onChange(id);
		},
	});
	const none = item(
		"",
		t("fields.noOwner"),
		<UserRound aria-hidden className="size-3.5" />,
	);
	const people = ids.map((id) => {
		const name = names.get(id) ?? "";
		return item(id, name, <EntityAvatar name={name} size="xs" />);
	});

	return (
		<Popover
			open={open}
			onOpenChange={(next) => {
				setOpen(next);
				if (!next) {
					setQuery("");
					setSearch("");
				}
			}}
		>
			<PopoverTrigger
				type="button"
				aria-label={t("fields.owner")}
				disabled={disabled}
				className={cn(PILL, "cursor-pointer hover:bg-muted/50")}
			>
				{content}
			</PopoverTrigger>
			<PopoverContent align="start" className="w-56 p-1">
				<SearchableList
					items={search ? people : [none, ...people]}
					label={t("fields.owner")}
					remote={
						canSearch
							? {
									query,
									onQueryChange: (next) => {
										setQuery(next);
										applySearch(next.trim());
									},
									hasMore: !!users.hasNextPage,
									isLoadingMore: users.isFetchingNextPage,
									isError: users.isError,
									onLoadMore: () => void users.fetchNextPage(),
								}
							: undefined
					}
				/>
			</PopoverContent>
		</Popover>
	);
}
