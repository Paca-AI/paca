import { describe, expect, it } from "vitest";
import { fromDxf, fromRaw, largestEmbeddedJpeg } from "./convert";

const bytes = (...values: number[]) => new Uint8Array(values).buffer;

describe("RAW previews", () => {
	/** SOI, the given segments, a scan of the given data, EOI. */
	const jpeg = (data: number[], segments: number[] = []) => [
		...[0xff, 0xd8],
		...segments,
		...[0xff, 0xda, 0, 2],
		...data,
		...[0xff, 0xd9],
	];
	const found = (raw: number[]) => [
		...new Uint8Array(largestEmbeddedJpeg(bytes(...raw)) as ArrayBuffer),
	];

	it("takes the largest embedded JPEG", () => {
		const large = jpeg([3, 4, 5]);
		expect(found([1, ...jpeg([2]), ...large, 9])).toEqual(large);
	});

	it("is not cut short by a thumbnail inside the metadata", () => {
		const thumbnail = jpeg([7]);
		const app1 = [0xff, 0xe1, 0, thumbnail.length + 2, ...thumbnail];
		const picture = jpeg([3, 4, 5], app1);
		expect(found([1, ...picture])).toEqual(picture);
	});

	// 2 MB of markers that never end a picture: a quadratic search takes minutes.
	it.each([
		["scans with no end", [0xff, 0xd8, 0xff, 0xda, 0, 2]],
		["segments that chain", [0xff, 0xd8, 0xff, 0xe0, 0, 4]],
	])("gives up quickly on %s", (_, unit) => {
		const hostile = new Uint8Array(2_000_000);
		for (let i = 0; i < hostile.length; i++) hostile[i] = unit[i % unit.length];
		expect(largestEmbeddedJpeg(hostile.buffer)).toBeNull();
	});

	it("fails on a file with none", () => {
		expect(() => fromRaw(bytes(1, 2, 3), "a.cr2")).toThrow();
	});
});

describe("DXF previews", () => {
	it("draws the drawing as a picture", async () => {
		const dxf = [
			...["0", "SECTION", "2", "ENTITIES", "0", "LINE", "8", "0"],
			...["10", "0", "20", "0", "11", "10", "21", "10"],
			...["0", "ENDSEC", "0", "EOF"],
		].join("\n");
		const out = await fromDxf(new TextEncoder().encode(dxf).buffer, "a.dxf");
		expect(out.filename).toBe("a.dxf.svg");
		expect(new TextDecoder().decode(out.buffer)).toContain(
			'<svg style="background:#fff"',
		);
		expect(new TextDecoder().decode(out.buffer)).toContain("<path");
		expect(new TextDecoder().decode(out.buffer)).toContain(
			'width="1600" height="1600"',
		);
	});
});
