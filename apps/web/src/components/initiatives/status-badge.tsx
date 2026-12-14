import { useTranslation } from "react-i18next";
import type { InitiativeStatus } from "@/lib/initiative-api";
import { STATUS_COLORS, STATUS_LABEL_KEYS } from "./initiative-meta";

export function StatusBadge({ status }: { status: InitiativeStatus }) {
	const { t } = useTranslation("initiatives");
	return (
		<span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full bg-muted/60 px-2 py-0.5 text-xs font-medium">
			<span
				aria-hidden
				className="size-1.5 rounded-full"
				style={{ background: STATUS_COLORS[status] }}
			/>
			{t(STATUS_LABEL_KEYS[status])}
		</span>
	);
}
