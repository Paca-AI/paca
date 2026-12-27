import { AlertTriangle } from "lucide-react";
import { useTranslation } from "react-i18next";

import { EntityAvatar } from "@/components/shared/entity-avatar";
import { Badge } from "@/components/ui/badge";
import { PACA_AVATAR_LIGHT } from "@/lib/provider-logos";
import { isOfficialPlugin } from "./plugin-display";

/** A plugin's avatar, marked when Paca publishes it. */
export function PluginAvatar({
	name,
	displayName,
	avatarUrl,
	size = "lg",
}: {
	name: string;
	displayName: string;
	avatarUrl?: string;
	size?: "lg" | "xl";
}) {
	const { t } = useTranslation("plugins");
	return (
		<div className="relative shrink-0">
			<EntityAvatar
				name={displayName}
				avatarUrl={avatarUrl}
				size={size}
				shape="rounded"
			/>
			{isOfficialPlugin(name) ? (
				<img
					src={PACA_AVATAR_LIGHT}
					alt={t("marketplace.card.official")}
					title={t("marketplace.card.official")}
					data-testid="paca-plugin-badge"
					className="absolute -right-1 -bottom-1 size-4 rounded-full bg-white object-contain p-px ring-2 ring-white"
				/>
			) : null}
		</div>
	);
}

export function LegacyBadge() {
	const { t } = useTranslation("plugins");
	return (
		<Badge
			variant="outline"
			className="gap-1 border-warning/60 text-xs text-warning"
		>
			<AlertTriangle className="size-3" />
			{t("marketplace.card.legacyPermissions.badge")}
		</Badge>
	);
}

export function LegacyNotice() {
	const { t } = useTranslation("plugins");
	return (
		<div
			role="alert"
			className="flex items-start gap-2 rounded-md border border-warning/50 bg-warning/10 px-3 py-2 text-xs text-warning"
		>
			<AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
			<span>{t("marketplace.card.legacyPermissions.description")}</span>
		</div>
	);
}
