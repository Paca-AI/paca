import { useQuery } from "@tanstack/react-query";
import { createFileRoute, useRouterState } from "@tanstack/react-router";
import {
	AlertTriangle,
	Download,
	GitBranch,
	LayoutList,
	Plus,
	Settings,
	Shield,
	Sparkles,
	Tag,
} from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { BlockingLinksSetting } from "@/components/projects/settings/BlockingLinksSetting";
import { CustomFieldsSettings } from "@/components/projects/settings/CustomFieldsSettings";
import { DangerZone } from "@/components/projects/settings/DangerZone";
import { ExportSettings } from "@/components/projects/settings/ExportSettings";
import { GeneralSettings } from "@/components/projects/settings/GeneralSettings";
import { GitSettings } from "@/components/projects/settings/GitSettings";
import { InteractionsMenuSetting } from "@/components/projects/settings/InteractionsMenuSetting";
import { JevSettings } from "@/components/projects/settings/JevSettings";
import { ProjectPagesSetting } from "@/components/projects/settings/ProjectPagesSetting";
import { RolesSettings } from "@/components/projects/settings/RolesSettings";
import { StartPageSetting } from "@/components/projects/settings/StartPageSetting";
import { TaskStatusesSettings } from "@/components/projects/settings/TaskStatusesSettings";
import { TaskTypesSettings } from "@/components/projects/settings/TaskTypesSettings";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { usePermissions } from "@/hooks/use-permissions";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { RemoteComponent } from "@/lib/plugins/loader";
import { usePluginRegistry } from "@/lib/plugins/registry";
import { projectQueryOptions } from "@/lib/project-api";
import { canEditProjectSettings } from "@/lib/project-settings-permissions";
import {
	pluginSectionId,
	resolveSectionFromHash,
} from "@/lib/settings-sections";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/settings/",
)({
	// Only the project itself is prefetched here (for the header's name —
	// and already warm from the parent $projectId route's own loader
	// anyway). Roles/members/task-statuses/task-types/custom-fields each
	// belong to exactly one lazily-rendered tab below and are fetched by
	// that tab's own component via useQuery, not prefetched here: each of
	// those needs its own project.*.read permission (project.roles.read,
	// project.members.read, project.settings.task_statuses.read, etc.), and
	// a role that's missing just one of them — a hand-edited custom role
	// especially — would previously fail this Promise.all and crash the
	// entire settings page, including the General/Danger Zone tabs that
	// role could otherwise use. A component-level useQuery fails softly
	// (that one tab shows an empty/loading state) instead of blocking the
	// whole route.
	loader: async ({ context: { queryClient }, params: { projectId } }) => {
		await queryClient.ensureQueryData(projectQueryOptions(projectId));
	},
	component: SettingsPage,
});

// ── Settings Page ─────────────────────────────────────────────────────────────

const NAV_ITEMS = [
	{
		id: "general",
		labelKey: "project.settingsPage.nav.general",
		icon: Settings,
	},
	{ id: "roles", labelKey: "project.settingsPage.nav.roles", icon: Shield },
	{
		id: "task-statuses",
		labelKey: "project.settingsPage.nav.taskStatuses",
		icon: LayoutList,
	},
	{
		id: "task-types",
		labelKey: "project.settingsPage.nav.taskTypes",
		icon: Tag,
	},
	{
		id: "custom-fields",
		labelKey: "project.settingsPage.nav.customFields",
		icon: Plus,
	},
	{
		id: "git",
		labelKey: "project.settingsPage.nav.git",
		icon: GitBranch,
	},
	{
		id: "jev",
		labelKey: "project.settingsPage.nav.jev",
		icon: Sparkles,
	},
	{
		id: "export",
		labelKey: "project.settingsPage.nav.export",
		icon: Download,
	},
	{
		id: "danger",
		labelKey: "project.settingsPage.nav.dangerZone",
		icon: AlertTriangle,
	},
] as const;

function SettingsPage() {
	const { t } = useTranslation("projects");
	const { projectId } = Route.useParams();
	const { data: project } = useQuery(projectQueryOptions(projectId));
	const { hasPermission } = usePermissions();
	const { hasProjectPermission } = useProjectPermissions(projectId);

	const canDelete = hasProjectPermission("projects:delete");
	const canEditProject = canEditProjectSettings(
		hasProjectPermission("projects:write"),
	);
	const canManageRoles = hasProjectPermission("roles:write");
	// Each schema area has its own write permission, independent of
	// tasks.write (which only governs editing a task's own content) — see
	// authz.PermissionProjectSettingsTaskTypesWrite's doc comment on the Go
	// side. Previously all three tabs were gated on tasks.write here, so
	// anyone who could edit a task (nearly every role) saw New/Edit/Delete
	// on all three even without the dedicated grant — the backend correctly
	// rejected the request, but the button shouldn't have been shown at all.
	const canManageTaskTypes =
		hasPermission("project.settings.task_types:write") ||
		hasProjectPermission("project.settings.task_types:write");
	const canManageTaskStatuses =
		hasPermission("project.settings.task_statuses:write") ||
		hasProjectPermission("project.settings.task_statuses:write");
	const canManageCustomFields =
		hasPermission("project.settings.custom_fields:write") ||
		hasProjectPermission("project.settings.custom_fields:write");

	// Exporting hands over the whole project in one file, so it has its own
	// permission (project.export) rather than riding on tasks.read — see
	// authz.PermissionProjectExport's doc comment on the Go side.
	const canExport =
		hasPermission("project:export") || hasProjectPermission("project:export");

	// Linking repositories rides on git:read / git:write (see the router gates).
	const canWriteGit =
		hasPermission("git:write") || hasProjectPermission("git:write");
	const canReadGit =
		canWriteGit ||
		hasPermission("git:read") ||
		hasProjectPermission("git:read");

	const canReadRoles =
		canManageRoles ||
		hasPermission("roles:read") ||
		hasProjectPermission("roles:read");

	const { getRegistrations } = usePluginRegistry();
	// A plugin tab is only listed for members who hold its requiredPermission.
	const pluginTabs = getRegistrations("project.settings.tab").filter(
		(r) =>
			!r.hidden &&
			(!r.requiredPermission || hasProjectPermission(r.requiredPermission)),
	);

	const visibleNavItems = NAV_ITEMS.filter((i) => {
		if (i.id === "danger") return canDelete;
		if (i.id === "export") return canExport;
		if (i.id === "roles") return canReadRoles;
		if (i.id === "git") return canReadGit;
		return true;
	});

	const [activeSection, setActiveSection] = useState<
		| "general"
		| "roles"
		| "task-statuses"
		| "task-types"
		| "custom-fields"
		| "git"
		| "jev"
		| "export"
		| "danger"
		| string
	>("general");

	// The open tab lives in the URL hash (see lib/settings-sections.ts), so a
	// tab can be linked to and returned to. Followed whenever the hash changes
	// — and again when the plugin tabs finish loading, since a plugin tab can't
	// be resolved before then. Only tabs this member can see are candidates.
	const navigate = Route.useNavigate();
	const hash = useRouterState({ select: (s) => s.location.hash });
	const hashSection = resolveSectionFromHash(
		hash,
		visibleNavItems.map((i) => i.id),
		pluginTabs,
	);
	useEffect(() => {
		if (hashSection) setActiveSection(hashSection);
	}, [hashSection]);

	const selectSection = (id: string) => {
		setActiveSection(id);
		// Mirror the choice into the URL (no new history entry per click).
		void navigate({ hash: id, replace: true });
	};

	return (
		<div className="flex flex-col min-h-0 flex-1">
			{/* Header */}
			<div className="relative overflow-hidden border-b border-border/50 shrink-0">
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
				<div className="relative px-6 py-7 max-w-6xl mx-auto w-full">
					<div className="flex items-center gap-2.5 mb-1">
						<Settings className="size-4 text-muted-foreground" />
						<h1 className="font-[Syne] text-2xl font-bold tracking-tight">
							{t("project.settingsPage.title")}
						</h1>
					</div>
					<p className="text-sm text-muted-foreground">
						{project?.name} · {t("project.settingsPage.subtitle")}
					</p>
				</div>
			</div>

			{/* Body */}
			<div className="flex-1 overflow-y-auto">
				<div className="max-w-6xl mx-auto w-full px-6 py-8 flex gap-10 items-start">
					{/* Sidebar nav — hidden on small screens */}
					<aside className="hidden lg:flex flex-col gap-1 w-48 shrink-0 sticky top-8">
						<p className="text-xs font-semibold uppercase tracking-widest text-muted-foreground/90 px-3 mb-1">
							{t("project.settingsPage.title")}
						</p>
						{visibleNavItems.map(({ id, labelKey, icon: Icon }) => (
							<button
								key={id}
								type="button"
								onClick={() => selectSection(id)}
								className={`flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition-colors text-left ${
									activeSection === id
										? "bg-accent text-foreground"
										: "text-muted-foreground hover:bg-accent/60 hover:text-foreground"
								} ${id === "danger" ? "mt-2 text-destructive/70 hover:text-destructive hover:bg-destructive/8" : ""}`}
							>
								<Icon className="size-3.5 shrink-0" />
								{t(labelKey)}
							</button>
						))}
						{pluginTabs.length > 0 && (
							<p className="text-xs font-semibold uppercase tracking-widest text-muted-foreground/90 px-3 mt-4 mb-1">
								{t("project.settingsPage.nav.plugins")}
							</p>
						)}
						{pluginTabs.map((reg) => (
							<button
								key={`${reg.pluginId}:${reg.component}`}
								type="button"
								onClick={() => selectSection(pluginSectionId(reg))}
								className={`flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition-colors text-left ${
									activeSection === `plugin:${reg.pluginId}:${reg.component}`
										? "bg-accent text-foreground"
										: "text-muted-foreground hover:bg-accent/60 hover:text-foreground"
								}`}
							>
								{reg.pluginName}
							</button>
						))}
					</aside>

					{/* Content */}
					<div className="flex-1 min-w-0">
						{/* Mobile section picker */}
						<div className="flex gap-1 mb-6 lg:hidden flex-wrap">
							{visibleNavItems.map(({ id, labelKey, icon: Icon }) => (
								<button
									key={id}
									type="button"
									onClick={() => selectSection(id)}
									className={`flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
										activeSection === id
											? "bg-accent text-foreground"
											: "text-muted-foreground hover:bg-accent/60 hover:text-foreground"
									}`}
								>
									<Icon className="size-3 shrink-0" />
									{t(labelKey)}
								</button>
							))}
							{pluginTabs.map((reg) => (
								<button
									key={`${reg.pluginId}:${reg.component}`}
									type="button"
									onClick={() => selectSection(pluginSectionId(reg))}
									className={`flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
										activeSection === `plugin:${reg.pluginId}:${reg.component}`
											? "bg-accent text-foreground"
											: "text-muted-foreground hover:bg-accent/60 hover:text-foreground"
									}`}
								>
									{reg.pluginName}
								</button>
							))}
						</div>

						{activeSection === "general" && (
							<>
								<GeneralSettings
									projectId={projectId}
									canEdit={canEditProject}
								/>
								<ProjectPagesSetting
									projectId={projectId}
									canEdit={canEditProject}
								/>
								<InteractionsMenuSetting
									projectId={projectId}
									canEdit={canEditProject}
								/>
								<StartPageSetting
									projectId={projectId}
									canEdit={canEditProject}
								/>
								<BlockingLinksSetting
									projectId={projectId}
									canEdit={canEditProject}
								/>
							</>
						)}
						{activeSection === "roles" && (
							<RolesSettings
								projectId={projectId}
								canManageRoles={canManageRoles}
							/>
						)}
						{activeSection === "task-statuses" && (
							<TaskStatusesSettings
								projectId={projectId}
								canWrite={canManageTaskStatuses}
							/>
						)}
						{activeSection === "task-types" && (
							<TaskTypesSettings
								projectId={projectId}
								canWrite={canManageTaskTypes}
							/>
						)}
						{activeSection === "custom-fields" && (
							<CustomFieldsSettings
								projectId={projectId}
								canWrite={canManageCustomFields}
							/>
						)}
						{activeSection === "git" && canReadGit && (
							<GitSettings projectId={projectId} canWrite={canWriteGit} />
						)}
						{activeSection === "jev" && (
							<JevSettings projectId={projectId} canEdit={canEditProject} />
						)}
						{activeSection === "export" && canExport && (
							<ExportSettings projectId={projectId} canExport={canExport} />
						)}
						{activeSection === "danger" && canDelete && (
							<DangerZone projectId={projectId} />
						)}
						{/* Plugin settings tabs */}
						{pluginTabs.map((reg) => {
							if (activeSection !== `plugin:${reg.pluginId}:${reg.component}`) {
								return null;
							}
							const authorized =
								!reg.requiredPermission ||
								hasProjectPermission(reg.requiredPermission);
							if (!authorized) {
								return (
									<NoPermissionState
										key={`${reg.pluginId}:${reg.component}`}
										title={t(
											"project.settingsPage.pluginTab.noPermission.title",
										)}
										description={t(
											"project.settingsPage.pluginTab.noPermission.description",
											{ pluginName: reg.pluginName },
										)}
									/>
								);
							}
							return (
								<RemoteComponent
									key={`${reg.pluginId}:${reg.component}`}
									registration={reg}
									componentProps={{
										projectId,
										// A tab with its own requiredPermission is single-tier —
										// having just passed the `authorized` check above means
										// canEdit is simply true. A tab with no requiredPermission
										// (fully open to any project member, the pre-existing
										// default) falls back to the original projects.write
										// check so its behavior is unchanged.
										canEdit: reg.requiredPermission ? true : canEditProject,
									}}
								/>
							);
						})}
					</div>
				</div>
			</div>
		</div>
	);
}
