import { createFileRoute } from "@tanstack/react-router";
import {
	InitiativeDetailPage,
	parseInitiativeDetailSearch,
} from "@/components/initiatives/initiative-detail-page";

export const Route = createFileRoute(
	"/_authenticated/initiatives/$initiativeId",
)({
	validateSearch: parseInitiativeDetailSearch,
	component: InitiativeRoute,
});

function InitiativeRoute() {
	const { initiativeId } = Route.useParams();
	const search = Route.useSearch();
	return (
		<InitiativeDetailPage
			key={initiativeId}
			initiativeId={initiativeId}
			search={search}
		/>
	);
}
