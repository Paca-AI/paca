import DOMPurify from "dompurify";

// No script, network, form or frame: a book is only text and its own pictures.
const POLICY =
	"default-src 'none'; img-src blob: data:; style-src 'unsafe-inline'";

/**
 * Builds the page a Kindle book is shown in. The markup is the file author's, so
 * it is sanitised here and displayed in a frame that cannot run script.
 */
export function mobiPage(sections: string[]): string {
	const body = sections
		.map((html) =>
			DOMPurify.sanitize(html, {
				ALLOWED_URI_REGEXP: /^(?:blob:|data:image\/|#)/i,
				FORBID_TAGS: ["style", "form", "input", "button", "textarea", "select"],
				FORBID_ATTR: ["style", "srcset", "ping"],
			}),
		)
		.join("<hr>");
	return `<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${POLICY}"><style>body{max-width:44rem;margin:0 auto;padding:1.5rem;font:16px/1.7 Georgia,serif;color:#172033;background:#fff}img{max-width:100%;height:auto}</style>${body}`;
}

export interface MobiBook {
	page: string;
	/** Frees the pictures `page` points at. Call once it is no longer shown. */
	close: () => void;
}

export async function readMobi(buffer: ArrayBuffer): Promise<MobiBook> {
	const [{ MOBI }, { unzlibSync }] = await Promise.all([
		import("foliate-js/mobi.js"),
		import("foliate-js/vendor/fflate.js"),
	]);
	const book = await new MOBI({ unzlib: unzlibSync }).open(
		new File([buffer], "book"),
	);
	try {
		const sections: string[] = [];
		for (const section of book.sections) {
			if (!section.load) continue;
			const url = await section.load();
			sections.push(await (await fetch(url)).text());
		}
		if (sections.length === 0)
			throw new Error("This book has no readable text");
		return { page: mobiPage(sections), close: () => book.destroy() };
	} catch (error) {
		book.destroy();
		throw error;
	}
}
