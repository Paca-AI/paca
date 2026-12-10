import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Bot } from "lucide-react";
import { useTranslation } from "react-i18next";
import {
	Tooltip,
	TooltipContent,
	TooltipProvider,
	TooltipTrigger,
} from "@/components/ui/tooltip";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import {
	type AgentConversation,
	activeConversationsQueryOptions,
} from "@/lib/agent-api";
import { useAgentDirectory } from "@/lib/agent-directory";
import { cn } from "@/lib/utils";

/** What an agent is doing with a task right now. */
interface TaskAgentActivity {
	state: "running" | "queued";
	agentId: string;
	conversationId: string;
}

/** The task's running conversation, or else its queued one; when `agentIds`
 *  is given, only those agents' conversations count. */
function taskAgentActivity(
	conversations: AgentConversation[],
	taskId: string,
	agentIds?: string[],
): TaskAgentActivity | null {
	const own = conversations.filter(
		(c) => c.task_id === taskId && (!agentIds || agentIds.includes(c.agent_id)),
	);
	const active =
		own.find((c) => c.status === "running") ??
		own.find((c) => c.status === "queued");
	if (!active) return null;
	return {
		state: active.status === "running" ? "running" : "queued",
		agentId: active.agent_id,
		conversationId: active.id,
	};
}

/** The agent conversation in progress for a task, if any: null for a task no
 *  queued or running conversation was started for, and for a user who may not
 *  read the conversations, for whom they are not requested at all. */
function useTaskAgentActivity(
	projectId: string,
	taskId: string,
	agentIds?: string[],
): TaskAgentActivity | null {
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const { data = null } = useQuery({
		...activeConversationsQueryOptions(projectId),
		enabled: hasProjectPermission("conversations:read"),
		select: (page) => taskAgentActivity(page.items, taskId, agentIds),
	});
	return data;
}

/** "<agent> is working on this task" / "<agent> has this task in its queue",
 *  without the name until the agent resolves. */
function useAgentActivityLabel(
	projectId: string,
	activity: TaskAgentActivity,
): string {
	const { t } = useTranslation("projects");
	const getAgent = useAgentDirectory(projectId);
	const name = getAgent(activity.agentId)?.name;
	const key = activity.state === "running" ? "agentWorking" : "agentQueued";
	return name ? t(`board.${key}.named`, { name }) : t(`board.${key}.unnamed`);
}

/** The bot itself: blinking while the agent works, still while it is queued. */
function ActivityBot({ state }: { state: TaskAgentActivity["state"] }) {
	return (
		<Bot
			className={cn("size-3.5", state === "running" && "agent-working-blink")}
			aria-hidden
		/>
	);
}

interface TaskAgentIndicatorProps {
	projectId: string;
	taskId: string;
	/** Count only these agents' conversations (the task detail's Assignees
	 *  row, where the bot sits next to the assignees' names). */
	agentIds?: string[];
	className?: string;
}

/** A bot on a task that an agent conversation was started for: blinking while
 *  the agent is working on it, grey and still while the conversation waits in
 *  the agent's queue. The tooltip names the agent. */
export function TaskAgentIndicator({
	projectId,
	taskId,
	agentIds,
	className,
}: TaskAgentIndicatorProps) {
	const activity = useTaskAgentActivity(projectId, taskId, agentIds);
	if (!activity) return null;
	return (
		<IndicatorBot
			projectId={projectId}
			activity={activity}
			className={className}
		/>
	);
}

function IndicatorBot({
	projectId,
	activity,
	className,
}: {
	projectId: string;
	activity: TaskAgentActivity;
	className?: string;
}) {
	const label = useAgentActivityLabel(projectId, activity);
	return (
		<TooltipProvider delay={200}>
			<Tooltip>
				<TooltipTrigger
					render={
						<span
							role="img"
							aria-label={label}
							className={cn(
								"inline-flex shrink-0",
								activity.state === "running"
									? "text-primary"
									: "text-muted-foreground",
								className,
							)}
						/>
					}
				>
					<ActivityBot state={activity.state} />
				</TooltipTrigger>
				<TooltipContent side="bottom">{label}</TooltipContent>
			</Tooltip>
		</TooltipProvider>
	);
}

/** The task detail's version of the indicator: a chip that says which agent
 *  is working on the task (or has it queued) and opens that conversation. */
export function TaskAgentChip({
	projectId,
	taskId,
}: {
	projectId: string;
	taskId: string;
}) {
	const activity = useTaskAgentActivity(projectId, taskId);
	if (!activity) return null;
	return <ChipLink projectId={projectId} activity={activity} />;
}

function ChipLink({
	projectId,
	activity,
}: {
	projectId: string;
	activity: TaskAgentActivity;
}) {
	const { t } = useTranslation("projects");
	const label = useAgentActivityLabel(projectId, activity);
	return (
		<Link
			to="/projects/$projectId/conversations/$conversationId"
			params={{ projectId, conversationId: activity.conversationId }}
			target="_blank"
			rel="noreferrer"
			title={t("taskDetail.activity.watchSession")}
			className={cn(
				"inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-semibold tracking-wide transition-colors duration-150",
				activity.state === "running"
					? "border-primary/30 bg-primary/10 text-primary hover:bg-primary/15"
					: "border-border/60 bg-muted/40 text-muted-foreground hover:bg-muted/60",
			)}
		>
			<ActivityBot state={activity.state} />
			{label}
		</Link>
	);
}
