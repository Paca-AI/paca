import { useTranslation } from "react-i18next";
import { Spinner } from "@/components/ui/spinner";

export function PreviewStatus({ failed }: { failed?: boolean }) {
	const { t } = useTranslation("files");
	return (
		<div className="flex h-full items-center justify-center gap-2 text-sm">
			{failed ? (
				<p>{t("preview.failed")}</p>
			) : (
				<>
					<Spinner className="size-5" />
					{t("preview.loading")}
				</>
			)}
		</div>
	);
}
