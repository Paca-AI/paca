import {
	keepPreviousData,
	useInfiniteQuery,
	useQuery,
} from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { Bot, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { AgentCard } from "@/components/projects/agents/agent-card";
import { AgentsEmptyState } from "@/components/projects/agents/agents-empty-state";
import { AgentsPageHeader } from "@/components/projects/agents/agents-page-header";
import {
	AcpSetupDialog,
	CreateAgentDialog,
} from "@/components/projects/agents/create-agent-dialog";
import { ImportBundleDialog } from "@/components/projects/agents/import-bundle-dialog";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { useCanAssignProjectRole } from "@/hooks/use-can-assign-project-role";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import {
	type AcpBridgeToken,
	type Agent,
	agentsInfiniteQueryOptions,
	llmModelsQueryOptions,
} from "@/lib/agent-api";
import { isForbiddenError } from "@/lib/api-error";
import { projectQueryOptions } from "@/lib/project-api";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/agents/",
)({
	validateSearch: (search: Record<string, unknown>) => ({
		create: search.create === true || search.create === "true",
	}),
	// Neither projectRolesQueryOptions (see below) nor the agent list itself
	// is prefetched here — a role holding only agents.write (no agents.read)
	// or only tasks.write (no project.roles.read) is an unusual but valid
	// combination, and prefetching either in the loader would crash this
	// entire page over one missing permission instead of showing
	// NoPermissionState in place of just the agent grid below.
	loader: async ({ context: { queryClient } }) => {
		await queryClient.ensureQueryData(llmModelsQueryOptions);
	},
	component: AgentsPage,
});

// ── Page ──────────────────────────────────────────────────────────────────────

function AgentsPage() {
	const { t } = useTranslation("projects");
	const { projectId } = Route.useParams();
	const { create } = Route.useSearch();
	const navigate = Route.useNavigate();
	const { hasProjectPermission, isLoading: isPermissionsLoading } =
		useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("agents:write");
	const canRead = hasProjectPermission("agents:read");
	// Creating an agent also grants it project membership at the chosen role,
	// so the API requires project.members.write in addition to agents.write
	// (GHSA-xxc8-ggm7-vmxp) — gate the create affordances on both so this
	// button doesn't invite a 403 for an agents.write-only Editor. Managing
	// an *existing* agent (AgentCard below, ACP bridge regen) stays on
	// canWrite alone — those routes weren't changed. The new agent's role_ids
	// are checked per role against roles:assign (hand-out is its own privilege,
	// like iam:PassRole), so that is required too.
	const { canAssignRoles } = useCanAssignProjectRole(projectId);
	const canCreate =
		canWrite && hasProjectPermission("project.members:write") && canAssignRoles;

	const { data: project } = useQuery(projectQueryOptions(projectId));
	// projectScopedAgentsQueryOptions server-side-filters out global-scope
	// agents invited into this project as members (see agent-api.ts's
	// AgentScope doc comment) — this page manages project-owned agents only;
	// global agents are configured from /admin/agents.
	// Search runs on the server (debounced) and agents page in by cursor.
	const [agentSearch, setAgentSearch] = useState("");
	const [debouncedAgentSearch, setDebouncedAgentSearch] = useState("");
	const applyAgentSearch = useDebouncedCallback(setDebouncedAgentSearch, 300);
	const {
		data: agentPages,
		isLoading: isDataLoading,
		isError,
		error,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
		isFetchNextPageError,
	} = useInfiniteQuery({
		...agentsInfiniteQueryOptions(projectId, {
			scope: "project",
			search: debouncedAgentSearch,
		}),
		enabled: canRead,
		placeholderData: keepPreviousData,
	});
	const agents = useMemo(
		() => agentPages?.pages.flatMap((p) => p.items) ?? [],
		[agentPages],
	);
	// While permissions are still loading, canRead defaults to false same as
	// a confirmed denial — guard on isPermissionsLoading (and fold it into
	// isLoading) so the page shows the skeleton instead of flashing
	// NoPermissionState first.
	const isLoading = isPermissionsLoading || isDataLoading;
	const noPermission =
		!isPermissionsLoading && (!canRead || (isError && isForbiddenError(error)));
	const [createOpen, setCreateOpen] = useState(create);
	const [importOpen, setImportOpen] = useState(false);
	const [acpSetupAgent, setAcpSetupAgent] = useState<Agent | null>(null);
	const [acpSetupToken, setAcpSetupToken] = useState<AcpBridgeToken | null>(
		null,
	);
	const [acpSetupKey, setAcpSetupKey] = useState<string | null>(null);

	// `?create=true` (from the agent picker's "no agents yet" empty state)
	// only needs to open the dialog once — leaving it in the URL would
	// reopen the dialog on every refresh/back-navigation after the user
	// closes it, so strip it once the dialog's opened state is consumed.
	function handleCreateOpenChange(nextOpen: boolean) {
		setCreateOpen(nextOpen);
		if (!nextOpen && create) {
			navigate({
				search: (prev) => ({ ...prev, create: false }),
				replace: true,
			});
		}
	}

	return (
		<div className="flex flex-col">
			{/* Header */}
			<AgentsPageHeader
				projectName={project?.name}
				canCreate={canCreate}
				canImport={canCreate && canRead}
				onCreate={() => setCreateOpen(true)}
				onImport={() => setImportOpen(true)}
			/>

			{/* Content */}
			<div className="p-6">
				{noPermission ? (
					<NoPermissionState
						icon={Bot}
						title={t("agents.page.noPermission.title")}
						description={t("agents.page.noPermission.description")}
					/>
				) : isLoading ? (
					<div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
						{Array.from({ length: 3 }).map((_, i) => (
							// biome-ignore lint/suspicious/noArrayIndexKey: skeleton
							<Skeleton key={i} className="h-36 rounded-xl" />
						))}
					</div>
				) : agents.length === 0 && !debouncedAgentSearch.trim() ? (
					<AgentsEmptyState
						canCreate={canCreate}
						onCreate={() => setCreateOpen(true)}
					/>
				) : (
					<>
						<div className="relative mb-4 max-w-sm">
							<Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
							<Input
								type="search"
								value={agentSearch}
								onChange={(e) => {
									setAgentSearch(e.target.value);
									applyAgentSearch(e.target.value);
								}}
								placeholder={t("agents.page.searchPlaceholder")}
								aria-label={t("agents.page.searchPlaceholder")}
								className="pl-8"
							/>
						</div>
						<div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
							{agents.map((agent) => (
								<AgentCard
									key={agent.id}
									agent={agent}
									projectId={projectId}
									canWrite={canWrite}
								/>
							))}
						</div>
						<LoadMoreSentinel
							hasMore={!!hasNextPage}
							isLoadingMore={isFetchingNextPage}
							isError={isFetchNextPageError}
							onLoadMore={() => void fetchNextPage()}
						/>
					</>
				)}
			</div>

			<CreateAgentDialog
				projectId={projectId}
				open={createOpen}
				onOpenChange={handleCreateOpenChange}
				onAcpAgentCreated={(agent, token, mcpKey) => {
					setAcpSetupAgent(agent);
					setAcpSetupToken(token);
					setAcpSetupKey(mcpKey);
				}}
			/>
			<ImportBundleDialog
				projectId={projectId}
				open={importOpen}
				onOpenChange={setImportOpen}
			/>
			<AcpSetupDialog
				projectId={projectId}
				agent={acpSetupAgent}
				token={acpSetupToken}
				mcpKey={acpSetupKey}
				open={acpSetupAgent !== null}
				canWrite={canWrite}
				onOpenChange={(v) => {
					if (!v) {
						setAcpSetupAgent(null);
						setAcpSetupToken(null);
						setAcpSetupKey(null);
					}
				}}
				onTokenGenerated={() =>
					setAcpSetupAgent((a) =>
						a ? { ...a, has_acp_bridge_token: true } : a,
					)
				}
			/>
		</div>
	);
}
