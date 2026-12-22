import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Target } from "lucide-react";
import { useTranslation } from "react-i18next";
import { badgeVariants } from "@/components/ui/badge";
import { usePermissions } from "@/hooks/use-permissions";
import { taskInitiativesQueryOptions } from "@/lib/initiative-api";
import { cn } from "@/lib/utils";

export function TaskInitiatives({
	projectId,
	taskId,
}: {
	projectId: string;
	taskId: string;
}) {
	const { t } = useTranslation("initiatives");
	const { hasPermission } = usePermissions();
	const canRead = hasPermission("initiatives:read");
	const { data, isError } = useQuery({
		...taskInitiativesQueryOptions(projectId, taskId),
		enabled: canRead,
	});

	if (!canRead || isError || !data?.length) return null;

	return (
		<ul aria-label={t("title")} className="flex flex-wrap gap-2">
			{data.map((item) => (
				<li key={item.id} className="min-w-0 max-w-full">
					<Link
						to="/initiatives/$initiativeId"
						params={{ initiativeId: item.id }}
						title={item.title}
						aria-label={
							item.inherited ? `${item.title} (${t("inherited")})` : undefined
						}
						className={cn(
							badgeVariants({ variant: "outline" }),
							"h-7 max-w-full gap-1.5 px-2.5",
						)}
					>
						<Target aria-hidden className="shrink-0 text-muted-foreground" />
						<span className="truncate">{item.title}</span>
						{item.inherited && (
							<span className="shrink-0 border-l pl-1.5 font-normal text-muted-foreground">
								{t("inherited")}
							</span>
						)}
					</Link>
				</li>
			))}
		</ul>
	);
}
