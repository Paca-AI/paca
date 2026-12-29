import { createFileRoute } from "@tanstack/react-router";
import { Puzzle } from "lucide-react";
import { useTranslation } from "react-i18next";
import { PluginInstalledList } from "@/components/plugins/PluginInstalledList";
import { PluginMarketplaceGrid } from "@/components/plugins/PluginMarketplaceGrid";
import { PluginPreferencesPanel } from "@/components/plugins/PluginPreferencesPanel";
import { requirePluginsWrite } from "@/components/plugins/require-plugins-write";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

const TABS = ["installed", "marketplace", "layout"] as const;
type Tab = (typeof TABS)[number];

export const Route = createFileRoute("/_authenticated/admin/plugins/")({
	validateSearch: (search: Record<string, unknown>): { tab?: Tab } => ({
		tab: TABS.find((t) => t === search.tab),
	}),
	beforeLoad: ({ context: { queryClient } }) =>
		requirePluginsWrite(queryClient),
	component: PluginSettingsPage,
});

function PluginSettingsPage() {
	const { t } = useTranslation("admin");
	const { tab = "installed" } = Route.useSearch();
	const navigate = Route.useNavigate();
	const setTab = (next: Tab) => void navigate({ search: { tab: next } });

	return (
		<div className="mx-auto flex w-full max-w-5xl flex-col gap-6 p-4 md:p-6">
			<div>
				<div className="mb-1 flex items-center gap-2.5">
					<div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
						<Puzzle className="size-4" />
					</div>
					<h1 className="text-xl font-semibold tracking-tight">
						{t("plugins.title")}
					</h1>
				</div>
				<p className="ml-10 text-sm text-muted-foreground">
					{t("plugins.description")}
				</p>
			</div>

			<Tabs
				value={tab}
				onValueChange={(v) => setTab(v as Tab)}
				className="gap-4"
			>
				<TabsList>
					<TabsTrigger value="installed">
						{t("plugins.tabs.installed")}
					</TabsTrigger>
					<TabsTrigger value="marketplace">
						{t("plugins.tabs.marketplace")}
					</TabsTrigger>
					<TabsTrigger value="layout">{t("plugins.tabs.layout")}</TabsTrigger>
				</TabsList>
				<TabsContent value="installed">
					<PluginInstalledList onBrowse={() => setTab("marketplace")} />
				</TabsContent>
				<TabsContent value="marketplace">
					<PluginMarketplaceGrid />
				</TabsContent>
				<TabsContent value="layout">
					<section className="rounded-xl border border-border/60 bg-card p-6">
						<h2 className="font-[Syne] text-base font-semibold">
							{t("plugins.layout.title")}
						</h2>
						<p className="mt-0.5 mb-4 text-sm text-muted-foreground">
							{t("plugins.layout.description")}
						</p>
						<PluginPreferencesPanel />
					</section>
				</TabsContent>
			</Tabs>
		</div>
	);
}
