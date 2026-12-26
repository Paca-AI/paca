import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { ArrowLeft, Lock } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ImportProgress } from "@/components/import/import-progress";
import { parseJiraImportSearch } from "@/components/import/jira-import-state";
import { JiraImportWizard } from "@/components/import/jira-import-wizard";
import { Skeleton } from "@/components/ui/skeleton";
import { usePermissions } from "@/hooks/use-permissions";

export const Route = createFileRoute("/_authenticated/import/jira")({
	validateSearch: parseJiraImportSearch,
	component: JiraImportPage,
});

function JiraImportPage() {
	const { t } = useTranslation("projects");
	const search = Route.useSearch();
	const navigate = useNavigate({ from: Route.fullPath });
	const { hasPermission, isLoading } = usePermissions();
	const started = search.project && search.import;
	const canImport =
		hasPermission("projects:create") && hasPermission("projects:import");

	return (
		// pb-24: on a phone the chat button floats over the bottom right corner,
		// where the wizard's Continue button is.
		<div className="mx-auto w-full max-w-2xl px-6 pt-8 pb-24">
			<Link
				to="/home"
				className="mb-4 inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
			>
				<ArrowLeft className="size-3" />
				{t("import.backHome")}
			</Link>
			<header className="mb-6">
				<h1 className="font-[Syne] text-2xl font-semibold">
					{t("import.title")}
				</h1>
				<p className="mt-1 text-sm text-muted-foreground">
					{t("import.subtitle")}
				</p>
			</header>

			{started ? (
				<div className="space-y-4">
					<ImportProgress
						projectId={search.project as string}
						importId={search.import as string}
					/>
					{canImport ? (
						<Link
							to="/import/jira"
							search={{}}
							className="inline-block text-xs font-medium text-primary hover:underline"
						>
							{t("import.progress.importAnother")}
						</Link>
					) : null}
				</div>
			) : isLoading ? (
				<Skeleton className="h-64 w-full rounded-xl" />
			) : canImport ? (
				<JiraImportWizard
					onStarted={(imp) =>
						navigate({
							search: { project: imp.project_id, import: imp.id },
						})
					}
				/>
			) : (
				<div className="flex flex-col items-center gap-2 rounded-xl border border-border/60 py-10 text-center">
					<Lock className="size-6 text-muted-foreground/50" />
					<p className="max-w-sm text-sm text-muted-foreground">
						{t("import.noPermission")}
					</p>
				</div>
			)}
		</div>
	);
}
