import { useMutation } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Lock, MailCheck } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button, buttonVariants } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import {
	MAX_ACCESS_REQUEST_MESSAGE,
	requestProjectAccess,
} from "@/lib/project-api";
import { cn } from "@/lib/utils";

/** What someone sees who follows a link into a project they may not open. It
 *  never names the project: the API answers the same for one that is not there. */
export function RequestAccess({ projectId }: { projectId: string }) {
	const { t } = useTranslation("projects");
	const messageId = useId();
	const [message, setMessage] = useState("");
	const request = useMutation({
		meta: { silent: true },
		mutationFn: () => requestProjectAccess(projectId, message.trim()),
	});
	const sent = request.isSuccess;
	const Icon = sent ? MailCheck : Lock;

	return (
		<div className="flex flex-1 flex-col items-center justify-center p-6">
			<div className="w-full max-w-sm space-y-5">
				<div className="flex flex-col items-center gap-3 text-center">
					<div className="flex size-12 items-center justify-center rounded-xl bg-primary/10">
						<Icon className="size-6 text-primary" aria-hidden="true" />
					</div>
					<div role={sent ? "status" : undefined}>
						<h1 className="text-lg font-semibold">
							{t(sent ? "requestAccess.sentTitle" : "requestAccess.title")}
						</h1>
						<p className="mt-1 text-sm text-muted-foreground">
							{t(
								sent
									? "requestAccess.sentDescription"
									: "requestAccess.description",
							)}
						</p>
					</div>
				</div>

				{!sent && (
					<form
						className="space-y-3"
						onSubmit={(e) => {
							e.preventDefault();
							request.mutate();
						}}
					>
						<div className="space-y-1.5">
							<label htmlFor={messageId} className="text-sm font-medium">
								{t("requestAccess.messageLabel")}
							</label>
							<Textarea
								id={messageId}
								value={message}
								onChange={(e) => setMessage(e.target.value)}
								placeholder={t("requestAccess.messagePlaceholder")}
								maxLength={MAX_ACCESS_REQUEST_MESSAGE}
								rows={3}
								className="text-sm"
							/>
						</div>
						{request.isError && (
							<p
								role="alert"
								className="rounded-lg bg-destructive/10 px-3 py-2 text-xs text-destructive"
							>
								{t("requestAccess.failed")}
							</p>
						)}
						<Button
							type="submit"
							className="w-full"
							disabled={request.isPending}
						>
							{request.isPending && (
								<Spinner aria-hidden="true" className="size-3.5" />
							)}
							{t("requestAccess.submit")}
						</Button>
					</form>
				)}

				<Link
					to="/home"
					className={cn(buttonVariants({ variant: "outline" }), "w-full")}
				>
					{t("requestAccess.backHome")}
				</Link>
			</div>
		</div>
	);
}
