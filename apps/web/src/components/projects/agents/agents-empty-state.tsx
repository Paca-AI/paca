import { Bot, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";

export function AgentsEmptyState({
	canCreate,
	onCreate,
}: {
	canCreate: boolean;
	onCreate: () => void;
}) {
	const { t } = useTranslation("projects");

	return (
		<div className="flex flex-col items-center justify-center gap-4 py-20 text-center">
			<div className="flex size-16 items-center justify-center rounded-2xl bg-muted/50">
				<Bot className="size-8 text-muted-foreground/90" />
			</div>
			<div>
				<p className="font-medium text-sm">{t("agents.page.empty.title")}</p>
				<p className="text-xs text-muted-foreground mt-1 max-w-xs">
					{t("agents.page.empty.description")}
				</p>
			</div>
			{canCreate && (
				<Button size="sm" onClick={onCreate}>
					<Plus className="size-4 mr-1.5" />
					{t("agents.page.empty.createFirstAgent")}
				</Button>
			)}
		</div>
	);
}
