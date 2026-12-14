import { describe, expect, it } from "vitest";
import { resolveLocale } from "./config";

// Pins the fallback chain for tags a browser can actually send: exact match,
// primary subtag, then the Chinese script-aware fallback. The script-vs-region
// rows matter most — an explicit Hans/Hant script always beats the region,
// because script is what the reader can actually read.
describe("resolveLocale", () => {
	it.each([
		// exact supported tags
		["zh-TW", "zh-TW"],
		["zh-CN", "zh-CN"],
		["en", "en"],
		// primary-subtag fallback for non-Chinese locales
		["en-US", "en"],
		["fr-CA", "fr"],
		["vi-VN", "vi"],
		// Traditional script or region readers land on zh-TW
		["zh-Hant", "zh-TW"],
		["zh-Hant-TW", "zh-TW"],
		["zh-Hant-HK", "zh-TW"],
		["zh-HK", "zh-TW"],
		["zh-MO", "zh-TW"],
		// Simplified-script readers stay on zh-CN even in Traditional regions
		["zh-Hans-HK", "zh-CN"],
		["zh-Hans-TW", "zh-CN"],
		["zh-Hans", "zh-CN"],
		["zh-Hans-CN", "zh-CN"],
		["zh-SG", "zh-CN"],
		["zh", "zh-CN"],
		// unrelated tags fall back to English
		["de-DE", "en"],
	])("%s resolves to %s", (input, expected) => {
		expect(resolveLocale(input)).toBe(expected);
	});
});
