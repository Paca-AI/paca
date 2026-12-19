import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { AvatarUpload } from "@/components/shared/avatar-upload";
import { Badge } from "@/components/ui/badge";
import {
	type Agent,
	agentQueryOptions,
	globalAgentQueryOptions,
} from "@/lib/agent-api";
import { useIdDirectory } from "@/lib/id-directory";
import { getMemberDirectory } from "@/lib/member-directory";
import { agentAvatar } from "@/lib/provider-logos";
import { ExportAgentBundleButton } from "./export-agent-bundle-button";

function formatTimestamp(iso: string, language: string): string {
	return new Intl.DateTimeFormat(language, {
		dateStyle: "medium",
		timeStyle: "short",
	}).format(new Date(iso));
}

export function AgentDetailHeader({
	agent,
	projectId,
	canWrite,
	canExport = false,
}: {
	agent: Agent;
	/** Absent for a global agent (no project of its own). */
	projectId?: string;
	canWrite: boolean;
	/** Project agents can be downloaded as a paca.config/v1 bundle. */
	canExport?: boolean;
}) {
	const { t, i18n } = useTranslation("projects");
	const qc = useQueryClient();

	// The creator's display name comes from the project member directory
	// (keyed by membership id and account id alike). At global scope there
	// is no project directory to resolve against, so the row is omitted
	// entirely there. Within a project the row shows a placeholder until
	// the lookup settles: `getMember` returns undefined both while the
	// batch is in flight and when the creator has left the project, and
	// only the settled state may fall back to the unknown label.
	const directory = getMemberDirectory(projectId ?? "");
	const getMember = useIdDirectory(directory);
	const creatorId = projectId ? agent.created_by : null;
	const creatorMember = creatorId ? getMember(creatorId) : undefined;
	const creatorName =
		creatorMember?.full_name || creatorMember?.username || undefined;
	const creatorResolved = creatorId ? directory.isResolved(creatorId) : false;

	return (
		<div className="border-b border-border/50 px-6 py-5 shrink-0">
			<div className="flex items-center gap-4">
				<AvatarUpload
					basePath={
						projectId
							? `/projects/${projectId}/agents/${agent.id}`
							: `/admin/agents/${agent.id}`
					}
					avatar={{ ...agentAvatar(agent, "full"), size: "lg" }}
					disabled={!canWrite}
					className="size-12 rounded-xl"
					labels={{
						change: t("agents.detail.avatar.change"),
						remove: t("agents.detail.avatar.remove"),
						uploading: t("agents.detail.avatar.uploading"),
						invalidType: t("agents.detail.avatar.errors.invalidType"),
						tooLarge: t("agents.detail.avatar.errors.tooLarge"),
						uploadFailed: t("agents.detail.avatar.errors.uploadFailed"),
						removeFailed: t("agents.detail.avatar.errors.removeFailed"),
					}}
					onChange={(result) => {
						qc.setQueryData(
							(projectId
								? agentQueryOptions(projectId, agent.id)
								: globalAgentQueryOptions(agent.id)
							).queryKey,
							(old) => (old ? { ...old, ...result } : old),
						);
						// The single-agent cache above only fixes this page. Every
						// other place that shows this agent's avatar — the agent
						// list/cards, the chat agent picker, the conversations list,
						// and (via project members) the team page and task
						// assignee/reporter chips — reads from separate query caches
						// that won't pick up the change until invalidated. A global
						// agent can also belong to several projects at once, so the
						// members invalidation matches every project's members query,
						// not just this one.
						qc.invalidateQueries({
							queryKey: projectId
								? ["projects", projectId, "agents"]
								: ["global-agents"],
						});
						qc.invalidateQueries({
							predicate: (query) =>
								query.queryKey[0] === "projects" &&
								query.queryKey[2] === "members",
						});
					}}
				/>
				<div className="min-w-0">
					<h1 className="text-lg font-semibold">{agent.name}</h1>
					<div className="flex items-center gap-2 mt-0.5">
						<span className="text-sm text-muted-foreground">
							@{agent.handle}
						</span>
						<span aria-hidden="true" className="text-muted-foreground/90">
							-
						</span>
						<Badge variant="secondary" className="text-xs">
							{agent.agent_type === "acp"
								? (agent.acp_provider ?? "acp")
								: agent.agent_type === "provider_cli"
									? (agent.cli_provider ?? "provider_cli")
									: agent.llm_provider}
						</Badge>
					</div>
				</div>
				<div className="ml-auto flex shrink-0 items-center gap-4">
					<dl className="space-y-1 text-right text-xs text-muted-foreground">
						{creatorId && (
							<div className="flex justify-end gap-2">
								<dt>{t("agents.detail.header.createdBy")}</dt>
								<dd className="font-medium text-foreground">
									{creatorResolved
										? (creatorName ??
											t("agents.detail.header.createdByUnknown"))
										: "—"}
								</dd>
							</div>
						)}
						<div className="flex justify-end gap-2">
							<dt>{t("agents.detail.header.createdAt")}</dt>
							<dd className="text-foreground">
								{formatTimestamp(agent.created_at, i18n.language)}
							</dd>
						</div>
						<div className="flex justify-end gap-2">
							<dt>{t("agents.detail.header.updatedAt")}</dt>
							<dd className="text-foreground">
								{formatTimestamp(agent.updated_at, i18n.language)}
							</dd>
						</div>
					</dl>
					{canExport && projectId ? (
						<ExportAgentBundleButton
							projectId={projectId}
							agentId={agent.id}
							agentHandle={agent.handle}
						/>
					) : null}
				</div>
			</div>
		</div>
	);
}
