import { Plus, X } from "lucide-react";
import { useId, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

// The API sends this instead of a stored MCP env or header value, and keeps
// what is stored when it gets it back for the same name (services/api's
// agentdom.MaskedValue).
const MASKED_VALUE = "***";

export type NameValueKind = "env" | "header";

export interface NameValueRow {
	id: number;
	name: string;
	/** Empty in a saved row until it is replaced: a value is never read back. */
	value: string;
	/** The name is stored on the server, so its value can be left as it is. */
	saved: boolean;
}

let nextRowId = 0;
const newRow = (name = "", value = ""): NameValueRow => ({
	id: nextRowId++,
	name,
	value,
	saved: false,
});

/** Rows for the names the API returned, each keeping its value for now. */
export function savedRows(values: Record<string, string> = {}): NameValueRow[] {
	return Object.keys(values).map((name) => ({ ...newRow(name), saved: true }));
}

const isBlank = (row: NameValueRow) =>
	!row.saved && !row.name.trim() && !row.value;

/** The map to send. It replaces the stored one, so a missing name is removed. */
export function rowsToValues(rows: NameValueRow[]): Record<string, string> {
	return Object.fromEntries(
		rows
			.filter((row) => !isBlank(row))
			.map((row) => [
				row.name.trim(),
				row.saved && !row.value ? MASKED_VALUE : row.value,
			]),
	);
}

/** What stops the rows from being sent, if anything. Blank rows are ignored. */
export function rowsProblem(
	rows: NameValueRow[],
): { duplicate: string } | "incomplete" | null {
	const names = rows.map((row) => row.name.trim()).filter(Boolean);
	const duplicate = names.find((name, i) => names.indexOf(name) !== i);
	if (duplicate) return { duplicate };
	const incomplete = rows.some(
		(row) =>
			!row.saved && !isBlank(row) && (!row.name.trim() || row.value === ""),
	);
	return incomplete ? "incomplete" : null;
}

/**
 * Reads `NAME=value` (env) or `Name: value` (header) lines, the way a README
 * or a .env file lists them. Lines without a name or a separator are skipped.
 */
export function parseNameValueLines(
	text: string,
	kind: NameValueKind,
): [name: string, value: string][] {
	return text.split(/\r?\n/).flatMap((line): [string, string][] => {
		const separator = line.indexOf(kind === "env" ? "=" : ":");
		const name = line.slice(0, Math.max(separator, 0)).trim();
		const value = line.slice(separator + 1).trim();
		if (!name) return [];
		// The quotes of a .env file are not part of the value, and nobody would
		// see that they were saved.
		return [
			[name, kind === "env" ? value.replace(/^(["'])(.*)\1$/, "$2") : value],
		];
	});
}

/**
 * The environment variables or headers of an MCP server, one row per name.
 * Values are typed blind and a saved one is never shown.
 */
export function NameValueFields({
	kind,
	rows,
	onChange,
}: {
	kind: NameValueKind;
	rows: NameValueRow[];
	onChange: (rows: NameValueRow[]) => void;
}) {
	const { t } = useTranslation("projects");
	const hintId = useId();
	const addButton = useRef<HTMLButtonElement>(null);
	const focusRow = useRef<number | null>(null);
	const problem = rowsProblem(rows);

	const update = (id: number, change: Partial<NameValueRow>) =>
		onChange(rows.map((row) => (row.id === id ? { ...row, ...change } : row)));

	const add = () => {
		const row = newRow();
		focusRow.current = row.id;
		onChange([...rows, row]);
	};

	const remove = (id: number) => {
		onChange(rows.filter((row) => row.id !== id));
		addButton.current?.focus();
	};

	const paste = (
		event: React.ClipboardEvent<HTMLInputElement>,
		target: NameValueRow,
	) => {
		const pasted = parseNameValueLines(
			event.clipboardData.getData("text"),
			kind,
		).map(([name, value]) => newRow(name, value));
		if (pasted.length === 0) return;
		event.preventDefault();
		onChange(rows.flatMap((row) => (row === target ? pasted : [row])));
	};

	return (
		<fieldset className="min-w-0 space-y-2" aria-describedby={hintId}>
			<legend className="text-sm leading-none font-medium">
				{kind === "env"
					? t("agents.detail.mcp.addDialog.envLabel")
					: t("agents.detail.mcp.addDialog.headersLabel")}
			</legend>
			<p id={hintId} className="text-xs text-muted-foreground">
				{rows.some((row) => row.saved)
					? t("agents.detail.mcp.values.savedHint")
					: t("agents.detail.mcp.values.pasteHint", {
							example: kind === "env" ? "NAME=value" : "Name: value",
						})}
			</p>
			{rows.map((row) => {
				const name = row.name.trim();
				return (
					<div key={row.id} className="flex items-center gap-2">
						{row.saved ? (
							<span
								className="w-2/5 shrink-0 truncate font-mono text-xs"
								title={row.name}
							>
								{row.name}
							</span>
						) : (
							<Input
								ref={(input: HTMLInputElement | null) => {
									if (!input || focusRow.current !== row.id) return;
									focusRow.current = null;
									input.focus();
								}}
								aria-label={t("agents.detail.mcp.values.name")}
								placeholder={kind === "env" ? "API_TOKEN" : "Authorization"}
								autoComplete="off"
								className="w-2/5 shrink-0 font-mono"
								value={row.name}
								onChange={(e) => update(row.id, { name: e.target.value })}
								onPaste={(e) => paste(e, row)}
							/>
						)}
						<Input
							type="password"
							// "off" does not stop a browser from filling in the login.
							autoComplete="new-password"
							aria-label={
								name
									? t("agents.detail.mcp.values.valueOf", { name })
									: t("agents.detail.mcp.values.value")
							}
							placeholder={
								row.saved ? t("agents.detail.mcp.values.unchanged") : undefined
							}
							className="font-mono"
							value={row.value}
							onChange={(e) => update(row.id, { value: e.target.value })}
						/>
						<Button
							type="button"
							variant="ghost"
							size="icon"
							className="size-7 shrink-0 text-muted-foreground hover:text-destructive"
							aria-label={
								name
									? t("agents.detail.remove", { name })
									: t("agents.detail.mcp.values.removeRow")
							}
							onClick={() => remove(row.id)}
						>
							<X className="size-3.5" />
						</Button>
					</div>
				);
			})}
			{problem && (
				<p role="status" className="text-xs text-muted-foreground">
					{problem === "incomplete"
						? t("agents.detail.mcp.values.incomplete")
						: t("agents.detail.mcp.values.duplicate", {
								name: problem.duplicate,
							})}
				</p>
			)}
			<Button
				ref={addButton}
				type="button"
				variant="outline"
				size="sm"
				onClick={add}
			>
				<Plus className="size-3.5" />
				{kind === "env"
					? t("agents.detail.envVars.addVariable")
					: t("agents.detail.mcp.values.addHeader")}
			</Button>
		</fieldset>
	);
}
