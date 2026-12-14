// The chips and pills Paca edits values with: a filter chip above a view and a
// property pill on a detail page, both opening the same menu.

import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Check, ChevronDown, Flag, UserRound } from "lucide-react";
import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import {
	getImportanceBucket,
	IMPORTANCE_BUCKET_VALUES,
	PRIORITY_LEVELS,
} from "@/components/projects/interactions/priority";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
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

/** Only someone who may list users picks among them; others can take the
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
	const users = useInfiniteQuery({
		...usersInfiniteQueryOptions(),
		enabled: !!onChange && hasPermission("users:read"),
	});
	const { data: me } = useQuery(currentUserQueryOptions);
	const { hasNextPage, isFetchingNextPage, isError, fetchNextPage } = users;
	useEffect(() => {
		if (hasNextPage && !isFetchingNextPage && !isError) void fetchNextPage();
	}, [hasNextPage, isFetchingNextPage, isError, fetchNextPage]);
	const names = new Map<string, string>();
	if (me) names.set(me.id, me.full_name || me.username);
	for (const user of users.data?.pages.flatMap((p) => p.items) ?? []) {
		names.set(user.id, user.full_name || user.username);
	}
	if (owner) names.set(owner.id, owner.name);
	const options: MenuOption[] = [
		{
			value: "",
			label: t("fields.noOwner"),
			mark: <UserRound aria-hidden className="size-3.5" />,
		},
		...[...names].map(([id, name]) => ({
			value: id,
			label: name,
			mark: <EntityAvatar name={name} size="xs" />,
		})),
	];
	return (
		<PickMenu
			label={t("fields.owner")}
			value={value}
			options={options}
			onChange={onChange}
			disabled={disabled}
		/>
	);
}
