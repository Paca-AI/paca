import { Plus, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import type { ConditionLeaf, ConditionTree } from "@/lib/automation-api";

// Match the API's per-branch limits (a lone comparison is level one).
const MAX_DEPTH = 8;
const MAX_LEAVES = 50;

export function newConditionLeaf(): ConditionLeaf {
	return { field: "status_id", operator: "equals" };
}

function countLeaves(tree: ConditionTree): number {
	if ("field" in tree) return 1;
	return tree.children.reduce((sum, child) => sum + countLeaves(child), 0);
}

function height(tree: ConditionTree): number {
	if ("field" in tree) return 1;
	return 1 + Math.max(...tree.children.map(height));
}

interface EditorProps {
	tree: ConditionTree;
	canEdit: boolean;
	onChange: (tree: ConditionTree) => void;
	renderLeaf: (
		leaf: ConditionLeaf,
		onChange: (leaf: ConditionLeaf) => void,
	) => ReactNode;
}

export function ConditionTreeEditor(props: EditorProps) {
	return (
		<TreeNode
			{...props}
			depth={1}
			canAdd={countLeaves(props.tree) < MAX_LEAVES}
		/>
	);
}

function TreeNode({
	tree,
	canEdit,
	onChange,
	renderLeaf,
	depth,
	canAdd,
	onRemove,
	parentNegated,
}: EditorProps & {
	depth: number;
	canAdd: boolean;
	onRemove?: () => void;
	parentNegated?: boolean;
}) {
	const { t } = useTranslation("projects");
	const group = "op" in tree ? tree : null;
	const negated = group?.op === "not";
	const canWrap = depth + height(tree) <= MAX_DEPTH;
	return (
		<div className="min-w-0 space-y-2">
			<div className="flex flex-wrap items-center gap-1 empty:hidden">
				{group &&
					!negated &&
					(["and", "or"] as const).map((op) => (
						<Button
							type="button"
							key={op}
							size="xs"
							variant={group.op === op ? "default" : "ghost"}
							aria-pressed={group.op === op}
							disabled={!canEdit}
							onClick={() => onChange({ ...group, op })}
						>
							{op === "and"
								? t("automation.nodeConfig.condition.logicAnd")
								: t("automation.nodeConfig.condition.logicOr")}
						</Button>
					))}
				{((canEdit && !parentNegated) || negated) && (
					<Button
						type="button"
						size="xs"
						variant={negated ? "default" : "outline"}
						aria-pressed={negated}
						disabled={!canEdit || (!negated && !canWrap)}
						onClick={() =>
							onChange(
								negated ? group.children[0] : { op: "not", children: [tree] },
							)
						}
					>
						{t("automation.nodeConfig.condition.logicNot")}
					</Button>
				)}
				{canEdit && !negated && (
					<Button
						type="button"
						size="xs"
						variant="ghost"
						disabled={!canAdd || !canWrap}
						onClick={() =>
							onChange({ op: "and", children: [tree, newConditionLeaf()] })
						}
					>
						<Plus />
						{t("automation.nodeConfig.condition.addGroup")}
					</Button>
				)}
				{canEdit && onRemove && (
					<Button
						type="button"
						size="icon-xs"
						variant="ghost"
						className="ml-auto"
						aria-label={t("automation.nodeConfig.condition.removeCondition")}
						onClick={onRemove}
					>
						<Trash2 />
					</Button>
				)}
			</div>
			{"field" in tree ? (
				renderLeaf(tree, onChange)
			) : (
				<div className="space-y-2 divide-y border-l-2 border-border pl-2 [&>div]:pb-2">
					{tree.children.map((child, index) => (
						<TreeNode
							// biome-ignore lint/suspicious/noArrayIndexKey: children are positional and have no persistent IDs
							key={index}
							tree={child}
							depth={depth + 1}
							parentNegated={negated}
							canEdit={canEdit}
							canAdd={canAdd}
							renderLeaf={renderLeaf}
							onChange={(next) =>
								onChange({ ...tree, children: tree.children.with(index, next) })
							}
							onRemove={
								negated
									? undefined
									: () => {
											const children = tree.children.filter(
												(_, i) => i !== index,
											);
											// Collapse a binary group when just one comparison remains.
											onChange(
												children.length === 1
													? children[0]
													: { ...tree, children },
											);
										}
							}
						/>
					))}
					{canEdit && !negated && (
						<Button
							type="button"
							variant="outline"
							size="xs"
							disabled={!canAdd}
							onClick={() =>
								onChange({
									...tree,
									children: [...tree.children, newConditionLeaf()],
								})
							}
						>
							<Plus />
							{t("automation.nodeConfig.condition.addCondition")}
						</Button>
					)}
				</div>
			)}
		</div>
	);
}
