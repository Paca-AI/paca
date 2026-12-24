import wasmUrl from "@cornerstonejs/codec-openjpeg/decodewasm?url";
import createOpenJpeg from "@cornerstonejs/codec-openjpeg/decodewasmjs";

/** Decodes a JPEG 2000 image to PNG bytes. */
export async function decodeJp2(buffer: ArrayBuffer): Promise<ArrayBuffer> {
	const openjpeg = await createOpenJpeg({ locateFile: () => wasmUrl });
	const decoder = new openjpeg.J2KDecoder();
	try {
		const input = new Uint8Array(buffer);
		decoder.getEncodedBuffer(input.length).set(input);
		decoder.decode();
		const { width, height, componentCount, bitsPerSample } =
			decoder.getFrameInfo();
		const data = decoder.getDecodedBuffer();
		const wide = bitsPerSample > 8;
		const samples = wide
			? new Uint16Array(data.buffer, data.byteOffset, data.byteLength / 2)
			: data;
		const shift = wide ? bitsPerSample - 8 : 0;

		const canvas = document.createElement("canvas");
		canvas.width = width;
		canvas.height = height;
		const context = canvas.getContext("2d");
		if (!context) throw new Error("Canvas is not available");
		const image = context.createImageData(width, height);
		const grey = componentCount < 3;
		for (let p = 0; p < width * height; p++) {
			const s = p * componentCount;
			for (let c = 0; c < 3; c++) {
				image.data[p * 4 + c] = samples[s + (grey ? 0 : c)] >> shift;
			}
			const alpha = componentCount === 2 || componentCount === 4;
			image.data[p * 4 + 3] = alpha
				? samples[s + componentCount - 1] >> shift
				: 255;
		}
		context.putImageData(image, 0, 0);
		const png = await new Promise<Blob | null>((resolve) =>
			canvas.toBlob(resolve, "image/png"),
		);
		if (!png) throw new Error("Could not encode the image");
		return png.arrayBuffer();
	} finally {
		decoder.delete();
	}
}
