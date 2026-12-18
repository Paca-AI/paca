import { Plus, Upload } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";

export function AgentsPageHeader({
	projectName,
	canCreate,
	canImport,
	onCreate,
	onImport,
}: {
	projectName?: string;
	canCreate: boolean;
	canImport: boolean;
	onCreate: () => void;
	onImport: () => void;
}) {
	const { t } = useTranslation("projects");

	return (
		<div className="relative overflow-hidden border-b border-border/50">
			<div
				className="pointer-events-none absolute inset-0 opacity-50"
				style={{
					backgroundImage:
						"radial-gradient(circle, color-mix(in oklch, var(--color-primary) 12%, transparent) 1px, transparent 1px)",
					backgroundSize: "20px 20px",
					maskImage:
						"radial-gradient(ellipse 70% 100% at 0% 0%, black 20%, transparent 70%)",
				}}
			/>
			<div className="relative flex items-end justify-between px-6 py-8">
				<div>
					<h1 className="font-[Syne] text-2xl font-bold tracking-tight">
						{t("agents.page.title")}
					</h1>
					<p className="mt-1 text-sm text-muted-foreground">
						{projectName} · {t("agents.page.subtitle")}
					</p>
				</div>
				<div className="flex items-center gap-2">
					{canImport ? (
						<Button
							size="sm"
							variant="outline"
							className="gap-1.5"
							onClick={onImport}
						>
							<Upload className="size-3.5" />
							{t("agents.configBundle.importButton")}
						</Button>
					) : null}
					{canCreate ? (
						<Button
							size="sm"
							className="gap-1.5 shadow-sm shadow-primary/20"
							onClick={onCreate}
						>
							<Plus className="size-3.5" />
							{t("agents.page.newAgent")}
						</Button>
					) : null}
				</div>
			</div>
		</div>
	);
}
