/** Content that Markdown written from scratch does not bring back. */
const EMBEDS: Record<string, string> = {
	teamMention: "mentions",
	taskReference: "task links",
	docReference: "document links",
	mermaid: "diagrams",
	annotationCard: "annotations",
	image: "images",
	video: "videos",
	audio: "audio",
	file: "files",
};

/** The kinds of embedded content in BlockNote blocks, in words. */
export function findEmbeds(content: unknown): string[] {
	const found = new Set<string>();
	const visit = (node: unknown) => {
		if (!node || typeof node !== "object") return;
		const { type } = node as { type?: unknown };
		if (typeof type === "string" && Object.hasOwn(EMBEDS, type))
			found.add(EMBEDS[type]);
		for (const child of Object.values(node)) visit(child);
	};
	visit(content);
	return [...found];
}
