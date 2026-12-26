/**
 * Turns the image-like types file-viewer cannot read into ones it can. Each
 * result is shown as a picture, so nothing in the source file can run.
 */
export interface Converted {
	buffer: ArrayBuffer;
	filename: string;
}

// A RAW file is the uploader's: both limits keep a crafted one from hanging the
// tab. No camera writes anywhere near this many segments before the picture.
const MAX_SEGMENTS = 512;

/** Every offset just past an end-of-image marker, in order. */
function endMarkers(bytes: Uint8Array): number[] {
	const ends: number[] = [];
	for (let i = 0; i + 1 < bytes.length; i++) {
		if (bytes[i] === 0xff && bytes[i + 1] === 0xd9) ends.push(i + 2);
	}
	return ends;
}

/** The first end-of-image at or after `from`, by binary search. */
function endAfter(ends: number[], from: number): number | null {
	let low = 0;
	let high = ends.length;
	while (low < high) {
		const middle = (low + high) >> 1;
		if (ends[middle] - 2 < from) low = middle + 1;
		else high = middle;
	}
	return ends[low] ?? null;
}

/**
 * Where the JPEG starting at `start` ends, or null if the browser cannot show
 * it. Segments are skipped by length, so the end of a thumbnail nested in the
 * metadata is not taken for the end of the picture.
 */
function jpegEnd(
	bytes: Uint8Array,
	ends: number[],
	start: number,
): number | null {
	let i = start + 2;
	for (let segments = 0; segments < MAX_SEGMENTS; segments++) {
		if (i + 3 >= bytes.length || bytes[i] !== 0xff) return null;
		const marker = bytes[i + 1];
		// Only baseline, extended and progressive JPEG; RAW sensor data is lossless.
		if (marker >= 0xc3 && marker <= 0xcf && marker !== 0xc4) return null;
		const next = i + 2 + ((bytes[i + 2] << 8) | bytes[i + 3]);
		if (marker === 0xda) return endAfter(ends, next);
		i = next;
	}
	return null;
}

/** Camera RAW files carry a JPEG preview; the largest one is the picture. */
export function largestEmbeddedJpeg(buffer: ArrayBuffer): ArrayBuffer | null {
	const bytes = new Uint8Array(buffer);
	const ends = endMarkers(bytes);
	let best: [number, number] | null = null;
	for (let i = 0; i + 2 < bytes.length; i++) {
		if (bytes[i] !== 0xff || bytes[i + 1] !== 0xd8 || bytes[i + 2] !== 0xff) {
			continue;
		}
		const end = jpegEnd(bytes, ends, i);
		if (end === null) continue;
		if (!best || end - i > best[1] - best[0]) best = [i, end];
		i = end - 1;
	}
	return best ? buffer.slice(best[0], best[1]) : null;
}

export function fromRaw(buffer: ArrayBuffer, name: string): Converted {
	const jpeg = largestEmbeddedJpeg(buffer);
	if (!jpeg) throw new Error("No embedded preview in this RAW file");
	return { buffer: jpeg, filename: `${name}.jpg` };
}

/**
 * `dxf` draws to 100% of its container with a viewBox that ends on the outer
 * lines. As a picture that is tiny and clipped, so size it and add a margin.
 */
function sizeSvg(svg: string): string {
	return svg.replace(
		/viewBox="([^"]+)"([^>]*?)width="100%" height="100%"/,
		(_, box: string, between: string) => {
			const [x, y, width, height] = box.split(/\s+/).map(Number);
			const margin = Math.max(width, height) * 0.02 || 1;
			const [w, h] = [width + 2 * margin, height + 2 * margin];
			const scale = 1600 / Math.max(w, h);
			return `viewBox="${x - margin} ${y - margin} ${w} ${h}"${between}width="${Math.round(w * scale)}" height="${Math.round(h * scale)}"`;
		},
	);
}

export async function fromDxf(
	buffer: ArrayBuffer,
	name: string,
): Promise<Converted> {
	const { Helper } = await import("dxf");
	const drawing = new Helper(new TextDecoder().decode(buffer)).toSVG();
	// Black is the default pen; keep it visible on a dark theme.
	// `dxf` breaks the line after the tag name, so match the name alone.
	const svg = sizeSvg(drawing).replace(
		/<svg\b/,
		'<svg style="background:#fff"',
	);
	return {
		buffer: new TextEncoder().encode(svg).buffer as ArrayBuffer,
		filename: `${name}.svg`,
	};
}

export async function fromJp2(
	buffer: ArrayBuffer,
	name: string,
): Promise<Converted> {
	const { decodeJp2 } = await import("./jp2");
	return { buffer: await decodeJp2(buffer), filename: `${name}.png` };
}
