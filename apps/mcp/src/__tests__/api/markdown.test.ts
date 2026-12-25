import { afterEach, expect, it } from "vitest";
import { toBlocks, toMarkdown } from "../../api/markdown.js";

const original = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
afterEach(() => {
	if (original) Object.defineProperty(globalThis, "localStorage", original);
	else Reflect.deleteProperty(globalThis, "localStorage");
});

it("loads the converter without a look at localStorage, which Node warns about", async () => {
	let looks = 0;
	const storage = {
		get: () => {
			looks++;
			return undefined;
		},
		configurable: true,
		enumerable: false,
		set: undefined,
	};
	Object.defineProperty(globalThis, "localStorage", storage);

	expect(await toMarkdown([{ type: "paragraph", content: "Hi" }])).toBe("Hi");
	const [blocks] = await Promise.all([toBlocks("Hello"), toBlocks("World")]);
	expect(blocks).toMatchObject([{ type: "paragraph" }]);
	expect(looks).toBe(0);
	expect(Object.getOwnPropertyDescriptor(globalThis, "localStorage")).toEqual(
		storage,
	);
});
