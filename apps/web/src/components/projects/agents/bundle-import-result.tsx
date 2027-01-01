import { Link } from "@tanstack/react-router";
import { CheckCircle2, KeyRound } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { ConfigBundleApplyResult } from "@/lib/config-bundle-api";

export function BundleImportResult({
	projectId,
	result,
}: {
	projectId: string;
	result: ConfigBundleApplyResult;
}) {
	const { t } = useTranslation("projects");
	const agents = result.agents ?? [];
	const automations = result.automations ?? [];

	return (
		<div className="space-y-4">
			<div className="flex items-center gap-2 text-sm font-semibold">
				<CheckCircle2 className="size-4 text-primary" />
				{t("agents.configBundle.import.importedTitle")}
			</div>

			{agents.length > 0 && (
				<div className="space-y-1.5">
					<p className="text-xs text-muted-foreground">
						{t("agents.configBundle.import.importedCount", {
							count: agents.length,
						})}
					</p>
					<div className="space-y-1.5">
						{agents.map((agent) => (
							<Link
								key={agent.id}
								to="/projects/$projectId/agents/$agentId"
								params={{ projectId, agentId: agent.id }}
								className="flex items-center justify-between gap-2 rounded-lg border border-border/60 bg-card px-3 py-2 transition-colors hover:bg-muted/40"
							>
								<span className="min-w-0">
									<span className="block truncate text-sm font-medium">
										{agent.name}
									</span>
									<span className="block truncate text-xs text-muted-foreground">
										@{agent.handle}
									</span>
								</span>
								<span className="shrink-0 text-xs text-primary">
									{t("agents.configBundle.import.openAgent")}
								</span>
							</Link>
						))}
					</div>
				</div>
			)}

			{automations.length > 0 && (
				<div className="space-y-1.5">
					<p className="text-xs text-muted-foreground">
						{t("agents.configBundle.import.automationsCreated", {
							count: automations.length,
						})}
					</p>
					<div className="space-y-1.5">
						{automations.map((automation) => (
							<Link
								key={automation.id}
								to="/projects/$projectId/automation/$automationId"
								params={{ projectId, automationId: automation.id }}
								className="flex items-center justify-between gap-2 rounded-lg border border-border/60 bg-card px-3 py-2 transition-colors hover:bg-muted/40"
							>
								<span className="min-w-0">
									<span className="block truncate text-sm font-medium">
										{automation.name}
									</span>
									<span className="block truncate text-xs text-muted-foreground">
										{t("agents.configBundle.import.automationInactive")}
									</span>
								</span>
								<span className="shrink-0 text-xs text-primary">
									{t("agents.configBundle.import.openAutomation")}
								</span>
							</Link>
						))}
					</div>
				</div>
			)}

			{result.secrets_required && result.secrets_required.length > 0 && (
				<div className="space-y-1.5 rounded-lg border border-border/60 bg-muted/30 p-3">
					<p className="flex items-center gap-1.5 text-xs font-semibold">
						<KeyRound className="size-3.5" />
						{t("agents.configBundle.import.secretsTitle")}
					</p>
					<p className="text-xs text-muted-foreground">
						{t("agents.configBundle.import.secretsHint")}{" "}
						{t("agents.configBundle.import.secretsWhere")}
					</p>
					<div className="flex flex-wrap gap-1.5">
						{result.secrets_required.map((secret) => (
							<code
								key={secret}
								className="rounded bg-background px-1.5 py-0.5 font-mono text-xs"
							>
								{secret}
							</code>
						))}
					</div>
				</div>
			)}

			{result.llm_key_required && result.llm_key_required.length > 0 && (
				<div className="space-y-1.5 rounded-lg border border-border/60 bg-muted/30 p-3">
					<p className="flex items-center gap-1.5 text-xs font-semibold">
						<KeyRound className="size-3.5" />
						{t("agents.configBundle.import.llmKeyTitle")}
					</p>
					<p className="text-xs text-muted-foreground">
						{t("agents.configBundle.import.llmKeyHint")}
					</p>
					<div className="flex flex-wrap gap-1.5">
						{result.llm_key_required.map((handle) => (
							<code
								key={handle}
								className="rounded bg-background px-1.5 py-0.5 font-mono text-xs"
							>
								{handle}
							</code>
						))}
					</div>
				</div>
			)}
		</div>
	);
}
