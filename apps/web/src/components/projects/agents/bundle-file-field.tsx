import { Upload } from "lucide-react";
import { useRef } from "react";
import { useTranslation } from "react-i18next";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";

export function BundleFileField({
	label,
	hint,
	fileName,
	error,
	disabled,
	onFile,
}: {
	label?: string;
	hint?: string;
	fileName: string;
	error: string | null;
	disabled?: boolean;
	onFile: (file: File | undefined) => void;
}) {
	const { t } = useTranslation("projects");
	const fieldLabel = label ?? t("agents.configBundle.import.fileLabel");
	const inputRef = useRef<HTMLInputElement>(null);

	return (
		<div className="space-y-1.5">
			<Label>{fieldLabel}</Label>
			<div className="flex items-center gap-2">
				<input
					ref={inputRef}
					type="file"
					accept=".json,application/json"
					aria-label={fieldLabel}
					className="sr-only"
					onChange={(e) => {
						const file = e.target.files?.[0];
						e.target.value = "";
						onFile(file);
					}}
				/>
				<Button
					type="button"
					variant="outline"
					size="sm"
					className="gap-1.5"
					disabled={disabled}
					onClick={() => inputRef.current?.click()}
				>
					<Upload className="size-3.5" />
					{t("agents.configBundle.import.chooseFile")}
				</Button>
				{fileName && (
					<span className="truncate text-sm text-muted-foreground">
						{fileName}
					</span>
				)}
			</div>
			<p className="text-xs text-muted-foreground">
				{hint ?? t("agents.configBundle.import.fileHint")}
			</p>
			{error && <InlineNotice tone="error">{error}</InlineNotice>}
		</div>
	);
}
