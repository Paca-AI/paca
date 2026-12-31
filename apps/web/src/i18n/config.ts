import i18next from "i18next";
import LanguageDetector from "i18next-browser-languagedetector";
import { initReactI18next } from "react-i18next";
import { onStorageKeyChange } from "@/lib/storage-sync";

export const SUPPORTED_LANGUAGES = [
	"en",
	"vi",
	"ko",
	"zh-CN",
	"zh-TW",
	"ja",
	"es",
	"fr",
	"ru",
	"pt-BR",
	"ka",
	"hu",
	"uk",
] as const;

export type SupportedLanguage = (typeof SUPPORTED_LANGUAGES)[number];

export const LOCALE_LABELS: Record<SupportedLanguage, string> = {
	en: "English",
	vi: "Tiếng Việt",
	ko: "한국어",
	"zh-CN": "简体中文",
	"zh-TW": "繁體中文（台灣）",
	ja: "日本語",
	es: "Español",
	fr: "Français",
	ru: "Русский",
	"pt-BR": "Português (Brasil)",
	ka: "ქართული",
	hu: "Magyar",
	uk: "Українська",
};

export const LOCALE_STORAGE_KEY = "locale";

// "en" ships eagerly — it's the fallbackLng, so it must always be available
// synchronously. Every other language is fetched on demand via loadLanguage()
// below. Eagerly globbing all nine locales here used to bundle ~1.2MB of
// translation JSON into main.tsx's entry chunk on every page load, regardless
// of which single language a given session actually uses.
const enModules = import.meta.glob("./locales/en/*.json", {
	eager: true,
}) as Record<string, { default: Record<string, unknown> }>;

const otherLocaleLoaders = import.meta.glob("./locales/*/*.json") as Record<
	string,
	() => Promise<{ default: Record<string, unknown> }>
>;

function namespaceFromPath(path: string): string {
	return path.match(/\/([^/]+)\.json$/)?.[1] ?? "";
}

const enResources: Record<string, Record<string, unknown>> = {};
for (const [path, mod] of Object.entries(enModules)) {
	enResources[namespaceFromPath(path)] = mod.default;
}

export function resolveLocale(language: string): SupportedLanguage {
	const exact = SUPPORTED_LANGUAGES.find((code) => code === language);
	if (exact) return exact;

	const base = language.split("-")[0];
	const baseMatch = SUPPORTED_LANGUAGES.find((code) => code === base);
	if (baseMatch) return baseMatch;

	// Browsers send Chinese locales the primary-subtag fallback cannot place:
	// zh-Hant-TW, zh-HK, zh-MO and friends all reduce to bare "zh", which is
	// not itself a supported language. An explicit script tag always wins —
	// zh-Hans-HK readers read Simplified even in a Traditional region — so
	// only when no script is specified do the TW/HK/MO regions imply
	// Traditional. Everything else Chinese reads Simplified.
	if (base === "zh") {
		if (/-hant\b/i.test(language)) return "zh-TW";
		if (/-hans\b/i.test(language)) return "zh-CN";
		return /-(tw|hk|mo)\b/i.test(language) ? "zh-TW" : "zh-CN";
	}

	return "en";
}

const loadedLanguages = new Set<SupportedLanguage>(["en"]);

/**
 * Fetches and registers a language's namespace bundles, once per language.
 * "en" is already loaded eagerly (see enResources above), so this is a no-op
 * for it.
 */
export async function loadLanguage(lang: SupportedLanguage): Promise<void> {
	if (loadedLanguages.has(lang)) return;

	const entries = Object.entries(otherLocaleLoaders).filter(([path]) =>
		path.startsWith(`./locales/${lang}/`),
	);
	const modules = await Promise.all(
		entries.map(async ([path, load]) => {
			const mod = await load();
			return [namespaceFromPath(path), mod.default] as const;
		}),
	);
	for (const [namespace, data] of modules) {
		i18next.addResourceBundle(lang, namespace, data, true, true);
	}
	loadedLanguages.add(lang);
}

function detectInitialLanguage(): SupportedLanguage {
	if (typeof window === "undefined") return "en";
	const stored = window.localStorage.getItem(LOCALE_STORAGE_KEY);
	if (stored) return resolveLocale(stored);
	return resolveLocale(window.navigator.language);
}

const initialLanguage = detectInitialLanguage();

i18next
	.use(LanguageDetector)
	.use(initReactI18next)
	.init({
		resources: { en: enResources },
		lng: initialLanguage,
		fallbackLng: "en",
		supportedLngs: SUPPORTED_LANGUAGES,
		defaultNS: "common",
		interpolation: {
			escapeValue: false,
		},
		detection: {
			order: ["localStorage", "navigator"],
			lookupLocalStorage: LOCALE_STORAGE_KEY,
			caches: ["localStorage"],
		},
	});

// Resolves once the *initial* language's resources are ready. "en" resolves
// immediately since it's bundled eagerly; any other language waits on one
// dynamic import. main.tsx awaits this before its first render so components
// never flash untranslated/raw keys.
export const i18nReady: Promise<void> =
	initialLanguage === "en" ? Promise.resolve() : loadLanguage(initialLanguage);

if (typeof window !== "undefined") {
	onStorageKeyChange(LOCALE_STORAGE_KEY, (event) => {
		if (event.newValue && event.newValue !== i18next.language) {
			const next = resolveLocale(event.newValue);
			loadLanguage(next)
				.then(() => i18next.changeLanguage(next))
				.catch((error) => {
					console.error(`i18n: failed to load language "${next}"`, error);
				});
		}
	});

	const syncHtmlLang = (language: string) => {
		document.documentElement.lang = language;
	};
	syncHtmlLang(i18next.language);
	i18next.on("languageChanged", syncHtmlLang);
}

export default i18next;
