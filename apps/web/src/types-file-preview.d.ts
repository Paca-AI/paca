declare module "foliate-js/mobi.js" {
	export class MOBI {
		constructor(options: { unzlib: (data: Uint8Array) => Uint8Array });
		open(file: File): Promise<{
			sections: { load?: () => Promise<string> }[];
			destroy(): void;
		}>;
	}
}

declare module "foliate-js/vendor/fflate.js" {
	export function unzlibSync(data: Uint8Array): Uint8Array;
}

declare module "dxf" {
	export class Helper {
		constructor(contents: string);
		toSVG(): string;
	}
}

declare module "@cornerstonejs/codec-openjpeg/decodewasmjs" {
	interface J2KDecoder {
		getEncodedBuffer(length: number): Uint8Array;
		decode(): void;
		getDecodedBuffer(): Uint8Array;
		getFrameInfo(): {
			width: number;
			height: number;
			componentCount: number;
			bitsPerSample: number;
		};
		delete(): void;
	}
	const create: (options: {
		locateFile: () => string;
	}) => Promise<{ J2KDecoder: new () => J2KDecoder }>;
	export default create;
}
