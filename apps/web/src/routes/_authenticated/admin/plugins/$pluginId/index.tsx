import { createFileRoute } from "@tanstack/react-router";

import { PluginDetail } from "@/components/plugins/PluginDetail";
import { requirePluginsWrite } from "@/components/plugins/require-plugins-write";

export const Route = createFileRoute(
	"/_authenticated/admin/plugins/$pluginId/",
)({
	beforeLoad: ({ context: { queryClient } }) =>
		requirePluginsWrite(queryClient),
	component: PluginPage,
});

function PluginPage() {
	const { pluginId } = Route.useParams();
	const navigate = Route.useNavigate();
	return (
		<div className="mx-auto w-full max-w-5xl p-4 md:p-6">
			<PluginDetail
				key={pluginId}
				name={pluginId}
				onRemoved={() => void navigate({ to: "/admin/plugins" })}
			/>
		</div>
	);
}
