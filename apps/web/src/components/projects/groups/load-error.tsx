import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";

/** Takes the place of a list that could not be loaded. */
export function LoadError({
	message,
	onRetry,
}: {
	message: string;
	onRetry: () => void;
}) {
	const { t } = useTranslation("projects");
	return (
		<div className="mx-4 mt-6 rounded-xl border border-destructive/20 bg-destructive/5 px-4 py-10 text-center text-sm text-destructive">
			{message}
			<div className="mt-2">
				<Button variant="outline" size="sm" onClick={onRetry}>
					{t("projectGroups.retry")}
				</Button>
			</div>
		</div>
	);
}
