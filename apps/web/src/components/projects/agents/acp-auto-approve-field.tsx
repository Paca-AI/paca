import { useTranslation } from "react-i18next";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";

interface AcpAutoApproveFieldProps {
	id: string;
	checked: boolean;
	onChange: (checked: boolean) => void;
	disabled?: boolean;
}

/** Who answers an acp agent's permission requests: its bridge, or a person. */
export function AcpAutoApproveField({
	id,
	checked,
	onChange,
	disabled,
}: AcpAutoApproveFieldProps) {
	const { t } = useTranslation("projects");
	return (
		<div className="flex items-center justify-between gap-3">
			<div className="space-y-1">
				<Label htmlFor={id}>{t("agents.acpAutoApprove.label")}</Label>
				<p id={`${id}-hint`} className="text-xs text-muted-foreground">
					{t(
						checked
							? "agents.acpAutoApprove.onHint"
							: "agents.acpAutoApprove.offHint",
					)}
				</p>
			</div>
			<Switch
				id={id}
				aria-describedby={`${id}-hint`}
				checked={checked}
				onCheckedChange={onChange}
				disabled={disabled}
			/>
		</div>
	);
}
