import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { DoNotDisturbCard } from "@/components/profile/DoNotDisturbCard";
import { PushNotificationsCard } from "@/components/profile/PushNotificationsCard";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import {
	taskReferenceModes,
	useTaskReferenceMode,
} from "@/hooks/use-task-reference-mode";
import { currentUserQueryOptions } from "@/lib/auth-api";
import { ExtensionPoint } from "@/lib/plugins/extension-point";

export const Route = createFileRoute("/_authenticated/account/preferences")({
	component: PreferencesPage,
});

function PreferencesPage() {
	const { t } = useTranslation("profile");
	const { data: user } = useQuery(currentUserQueryOptions);
	const { mode, setMode } = useTaskReferenceMode();

	return (
		<div className="flex flex-col gap-6">
			<div>
				<h2 className="text-lg font-semibold">{t("preferences.title")}</h2>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("preferences.subtitle")}
				</p>
			</div>
			<Card>
				<CardHeader>
					<CardTitle id="task-reference-display">
						{t("preferences.taskReferences.title")}
					</CardTitle>
				</CardHeader>
				<CardContent>
					<NativeSelect
						aria-labelledby="task-reference-display"
						value={mode}
						onChange={(event) => {
							const next = taskReferenceModes.find(
								(value) => value === event.target.value,
							);
							if (next) setMode(next);
						}}
					>
						{taskReferenceModes.map((value) => (
							<NativeSelectOption key={value} value={value}>
								{t(`preferences.taskReferences.${value}`)}
							</NativeSelectOption>
						))}
					</NativeSelect>
				</CardContent>
			</Card>
			<DoNotDisturbCard />
			<PushNotificationsCard />
			{user ? (
				<ExtensionPoint
					point="user.settings.tab"
					componentProps={{ userId: user.id }}
				/>
			) : null}
		</div>
	);
}
