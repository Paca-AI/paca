import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { ExternalLink, Sparkles } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { ReportIssueButton } from "@/components/report-issue-button";

import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { type ReleaseEntry, releasesQueryOptions } from "@/lib/changelog-api";
import { cn } from "@/lib/utils";

export const Route = createFileRoute("/_authenticated/admin/changelog/")({
	component: ChangelogPage,
});

// ── Minimal, safe markdown rendering for GitHub release notes ────────────────
// Handles the common cases (headings, bullet lists, **bold**, `code`, markdown
// links, bare URLs, and GitHub @mentions) without pulling in a markdown
// dependency or using dangerouslySetInnerHTML.

// Only http(s)/mailto links are allowed in release notes; anything else
// (javascript:, data:, …) is rendered as plain text to avoid XSS.
function safeHref(url: string): string | undefined {
	try {
		const u = new URL(url, window.location.origin);
		if (
			u.protocol === "http:" ||
			u.protocol === "https:" ||
			u.protocol === "mailto:"
		) {
			return url;
		}
	} catch {
		// invalid URL → not rendered as a link
	}
	return undefined;
}

const INLINE_PATTERN_SOURCE = [
	"\\*\\*(?<bold>[^*]+)\\*\\*",
	"`(?<code>[^`]+)`",
	"\\[(?<linkText>[^\\]]+)\\]\\((?<linkUrl>[^)]+)\\)",
	"<(?<angleUrl>https?://[^>\\s]+)>",
	"(?<url>https?://[^\\s<>'\"`*]+)",
	"(?<![\\w/])@(?<username>[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?)(?![\\w/])",
].join("|");

const PR_URL_PATTERN = /^https?:\/\/github\.com\/[^/]+\/[^/]+\/pull\/\d+/i;

const PR_LINK_CLASS =
	"font-medium text-primary underline underline-offset-2 hover:text-primary/80";

const USER_LINK_CLASS = "font-medium text-info hover:underline";

const TRAILING_URL_PUNCTUATION = /[.,;:!?'"*]+$/;

// Trim sentence punctuation and unbalanced closing brackets from a bare URL.
function trimUrl(raw: string): string {
	let url = raw.replace(TRAILING_URL_PUNCTUATION, "");
	while (url.length > 1) {
		const last = url[url.length - 1];
		if (last !== ")" && last !== "]") break;
		const opener = last === ")" ? "(" : "[";
		const opens = url.split(opener).length - 1;
		const closes = url.split(last).length - 1;
		if (closes <= opens) break;
		url = url.slice(0, -1).replace(TRAILING_URL_PUNCTUATION, "");
	}
	return url;
}

function externalLink(href: string, label: string, key: number): ReactNode {
	return (
		<a
			key={key}
			href={href}
			target="_blank"
			rel="noopener noreferrer"
			className={
				PR_URL_PATTERN.test(href)
					? PR_LINK_CLASS
					: "text-primary hover:underline"
			}
		>
			{label}
		</a>
	);
}

function renderInline(text: string): ReactNode[] {
	const nodes: ReactNode[] = [];
	const regex = new RegExp(INLINE_PATTERN_SOURCE, "gi");
	let last = 0;
	let key = 0;
	let m: RegExpExecArray | null = regex.exec(text);
	while (m !== null) {
		if (m.index > last) nodes.push(text.slice(last, m.index));
		const groups = m.groups ?? {};
		if (groups.bold !== undefined) {
			nodes.push(<strong key={key++}>{groups.bold}</strong>);
		} else if (groups.code !== undefined) {
			nodes.push(
				<code
					key={key++}
					className="rounded bg-muted px-1 py-0.5 text-xs font-mono"
				>
					{groups.code}
				</code>,
			);
		} else if (groups.linkText !== undefined) {
			const href = safeHref(groups.linkUrl ?? "");
			nodes.push(
				href ? externalLink(href, groups.linkText, key++) : groups.linkText,
			);
		} else if (groups.angleUrl !== undefined) {
			const href = safeHref(groups.angleUrl);
			nodes.push(
				href
					? externalLink(href, groups.angleUrl, key++)
					: `<${groups.angleUrl}>`,
			);
		} else if (groups.url !== undefined) {
			const url = trimUrl(groups.url);
			const trailing = groups.url.slice(url.length);
			const href = safeHref(url);
			nodes.push(href ? externalLink(href, url, key++) : url);
			if (trailing) nodes.push(trailing);
		} else if (groups.username !== undefined) {
			nodes.push(
				<a
					key={key++}
					href={`https://github.com/${groups.username}`}
					target="_blank"
					rel="noopener noreferrer"
					className={USER_LINK_CLASS}
				>
					@{groups.username}
				</a>,
			);
		}
		last = m.index + m[0].length;
		m = regex.exec(text);
	}
	if (last < text.length) nodes.push(text.slice(last));
	return nodes;
}

function renderNotes(body: string): ReactNode {
	const normalized = body.replace(/\r\n/g, "\n");
	const lines = normalized.split("\n");
	const blocks: ReactNode[] = [];
	let bullets: ReactNode[] = [];

	const flush = () => {
		if (bullets.length) {
			blocks.push(
				<ul
					key={`ul-${blocks.length}`}
					className="list-disc space-y-1 pl-5 text-sm text-muted-foreground"
				>
					{bullets}
				</ul>,
			);
			bullets = [];
		}
	};

	lines.forEach((line) => {
		const t = line.trim();
		if (!t) {
			flush();
			return;
		}
		if (/^#{1,6}\s/.test(t)) {
			flush();
			blocks.push(
				<h3
					key={`h-${blocks.length}`}
					className="mt-3 text-sm font-semibold text-foreground"
				>
					{renderInline(t.replace(/^#{1,6}\s/, ""))}
				</h3>,
			);
			return;
		}
		if (/^[-*]\s/.test(t)) {
			bullets.push(
				<li key={`li-${blocks.length}-${bullets.length}`}>
					{renderInline(t.replace(/^[-*]\s/, ""))}
				</li>,
			);
			return;
		}
		flush();
		blocks.push(
			<p
				key={`p-${blocks.length}`}
				className="text-sm leading-relaxed text-muted-foreground"
			>
				{renderInline(t)}
			</p>,
		);
	});
	flush();
	return <div className="space-y-1.5">{blocks}</div>;
}

function formatDate(iso: string, locale: string): string {
	if (!iso) return "";
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return "";
	return d.toLocaleDateString(locale, {
		year: "numeric",
		month: "short",
		day: "numeric",
	});
}

function ReleaseCard({
	release,
	currentLabel,
}: {
	release: ReleaseEntry;
	currentLabel: string;
}) {
	const { i18n } = useTranslation();
	return (
		<article
			className={cn(
				"rounded-xl border bg-card p-5",
				release.isCurrent ? "border-primary" : "border-border",
			)}
		>
			<div className="mb-3 flex flex-wrap items-center gap-2">
				<h2 className="text-base font-semibold text-foreground">
					{release.name}
				</h2>
				{release.isCurrent ? (
					<Badge className="bg-primary text-primary-foreground">
						{currentLabel}
					</Badge>
				) : null}
				<span className="ml-auto text-xs text-muted-foreground">
					{formatDate(release.publishedAt, i18n.language)}
				</span>
				{release.url ? (
					<a
						href={release.url}
						target="_blank"
						rel="noopener noreferrer"
						className="text-muted-foreground transition-colors hover:text-foreground"
						aria-label={release.tag}
					>
						<ExternalLink className="size-3.5" />
					</a>
				) : null}
			</div>
			{release.body ? (
				renderNotes(release.body)
			) : (
				<p className="text-sm text-muted-foreground">—</p>
			)}
		</article>
	);
}

function ChangelogPage() {
	const { t } = useTranslation("admin");
	const { data, isLoading, isError, error } = useQuery(releasesQueryOptions());

	return (
		<div className="mx-auto flex w-full max-w-3xl flex-col gap-6 p-6">
			<header className="flex items-start gap-3">
				<div className="mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 ring-1 ring-primary/20">
					<Sparkles className="size-4 text-primary" />
				</div>
				<div>
					<h1 className="text-xl font-bold text-foreground">
						{t("changelog.title")}
					</h1>
					<p className="mt-0.5 text-sm text-muted-foreground">
						{t("changelog.description")}
					</p>
				</div>
			</header>

			{isLoading ? (
				<div className="space-y-4">
					{[0, 1, 2].map((i) => (
						<Skeleton key={i} className="h-32 w-full rounded-xl" />
					))}
				</div>
			) : isError ? (
				<div className="flex flex-col items-start gap-3 rounded-xl border border-border bg-card p-6 text-sm text-muted-foreground">
					{t("changelog.error")}
					<ReportIssueButton error={error} />
				</div>
			) : !data || data.releases.length === 0 ? (
				<div className="rounded-xl border border-border bg-card p-6 text-sm text-muted-foreground">
					{t("changelog.empty")}
				</div>
			) : (
				<div className="space-y-4">
					{data.releases.map((release) => (
						<ReleaseCard
							key={release.tag}
							release={release}
							currentLabel={t("changelog.current")}
						/>
					))}
				</div>
			)}
		</div>
	);
}
