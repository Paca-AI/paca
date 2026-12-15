import { Check, Search } from "lucide-react";
import { useEffect, useRef } from "react";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import type { User } from "@/lib/admin-api";
import { userAvatar } from "@/lib/provider-logos";

export function UserPickerItem({
	user,
	selected,
	onSelect,
}: {
	user: User;
	selected: boolean;
	onSelect: (user: User) => void;
}) {
	const display = user.full_name || user.username;
	return (
		<button
			type="button"
			className={`flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-sm transition-colors hover:bg-accent ${selected ? "bg-accent" : ""}`}
			onClick={() => onSelect(user)}
		>
			<EntityAvatar {...userAvatar(user)} size="md" />
			<div className="min-w-0 flex-1">
				<span className="font-medium truncate block">{display}</span>
				{user.full_name && (
					<span className="text-xs text-muted-foreground truncate block">
						@{user.username}
					</span>
				)}
			</div>
			{selected && <Check className="size-4 shrink-0 text-primary" />}
		</button>
	);
}

export function PickerSearch({
	value,
	onChange,
	placeholder,
}: {
	value: string;
	onChange: (value: string) => void;
	placeholder: string;
}) {
	const ref = useRef<HTMLInputElement>(null);
	useEffect(() => ref.current?.focus(), []);
	return (
		<div className="flex items-center gap-2 px-3 py-2 border-b border-border/50">
			<Search className="size-3.5 shrink-0 text-muted-foreground" />
			<input
				ref={ref}
				className="flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
				placeholder={placeholder}
				value={value}
				onChange={(e) => onChange(e.target.value)}
			/>
		</div>
	);
}
