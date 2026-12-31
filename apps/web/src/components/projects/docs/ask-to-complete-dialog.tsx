import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { MemberSelect } from "@/components/shared/member-select";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { type Document, docUrl } from "@/lib/doc-api";
import { createTask } from "@/lib/interaction-api";
import { useMemberDirectory } from "@/lib/member-directory";

const paragraph = (content: unknown[]) => ({ type: "paragraph", content });
const text = (value: string) => ({ type: "text", text: value, styles: {} });

/**
 * Asks a person of the project to complete a document: an ordinary task,
 * assigned to them, that links to it. The assignment notifies them, by email
 * too where an email plugin is installed.
 */
export function AskToCompleteDialog({
	projectId,
	doc,
	onClose,
}: {
	projectId: string;
	doc: Document;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const id = useId();
	const navigate = useNavigate();
	const qc = useQueryClient();
	const getMember = useMemberDirectory(projectId);
	const [memberId, setMemberId] = useState("");
	const [message, setMessage] = useState("");
	const [dueDate, setDueDate] = useState("");

	const ask = useMutation({
		mutationFn: () =>
			createTask(projectId, {
				title: t("docs.editorPage.askToComplete.taskTitle", {
					title: doc.title,
				}),
				assignee_ids: [memberId],
				due_date: dueDate ? `${dueDate}T00:00:00Z` : null,
				description: [
					...message
						.split("\n")
						.filter((line) => line.trim())
						.map((line) => paragraph([text(line)])),
					paragraph([
						{
							type: "link",
							href: docUrl(projectId, doc.id),
							content: [text(doc.title)],
						},
					]),
				],
			}),
		onSuccess: (task) => {
			void qc.invalidateQueries({ queryKey: ["projects", projectId, "tasks"] });
			const member = getMember(memberId);
			toast.add({
				type: "success",
				title: t("docs.editorPage.askToComplete.created", {
					name: member?.full_name || member?.username,
				}),
				actionProps: {
					children: t("docs.editorPage.askToComplete.openTask"),
					onClick: () =>
						void navigate({
							to: "/projects/$projectId/tasks/$taskId",
							params: { projectId, taskId: task.id },
						}),
				},
			});
			onClose();
		},
	});

	return (
		<Dialog open onOpenChange={(open) => !open && onClose()}>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle>{t("docs.editorPage.askToComplete.title")}</DialogTitle>
					<DialogDescription>
						{t("docs.editorPage.askToComplete.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="flex flex-col gap-4">
					<div className="flex flex-col gap-1.5">
						<p className="text-sm leading-none font-medium">
							{t("docs.editorPage.askToComplete.member")}
						</p>
						<MemberSelect
							projectId={projectId}
							value={memberId}
							onChange={setMemberId}
							memberType="human"
							placeholder={t("docs.editorPage.askToComplete.memberPlaceholder")}
						/>
					</div>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor={`${id}-message`}>
							{t("docs.editorPage.askToComplete.message")}
						</Label>
						<Textarea
							id={`${id}-message`}
							value={message}
							onChange={(e) => setMessage(e.target.value)}
							placeholder={t(
								"docs.editorPage.askToComplete.messagePlaceholder",
							)}
							rows={3}
						/>
					</div>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor={`${id}-due`}>
							{t("docs.editorPage.askToComplete.dueDate")}
						</Label>
						<Input
							id={`${id}-due`}
							type="date"
							value={dueDate}
							onChange={(e) => setDueDate(e.target.value)}
						/>
					</div>
				</div>
				<DialogFooter>
					<DialogClose render={<Button variant="outline" />}>
						{t("team.addMemberDialog.cancel")}
					</DialogClose>
					<Button
						disabled={!memberId || ask.isPending}
						onClick={() => ask.mutate()}
					>
						{t("docs.editorPage.askToComplete.submit")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
