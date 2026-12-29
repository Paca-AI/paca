import { describe, expect, it } from "vitest";
import type { JiraPerson } from "@/lib/import-api";
import {
	cleanPrefix,
	initialChoices,
	parseJiraImportSearch,
	peopleMap,
	stepForError,
	wizardError,
} from "./jira-import-state";

const apiError = (code: string) => ({
	response: { status: 422, data: { error_code: code } },
});

describe("wizardError", () => {
	it.each([
		["IMPORT_SOURCE_INVALID", "connection", "invalid"],
		["IMPORT_SOURCE_UNAUTHORIZED", "connection", "unauthorized"],
		["IMPORT_SOURCE_NOT_FOUND", "connection", "notFound"],
		["IMPORT_SOURCE_UNAVAILABLE", "connection", "unavailable"],
		["PROJECT_IMPORT_UNAVAILABLE", "connection", "noEncryptionKey"],
		["PROJECT_NAME_TAKEN", "name", "nameTaken"],
		["PROJECT_PREFIX_INVALID", "prefix", "prefixInvalid"],
		["SOMETHING_ELSE", "connection", "generic"],
	])("maps %s to the %s field", (code, field, key) => {
		expect(wizardError(apiError(code))).toEqual({ field, key });
	});

	it("treats a network failure as generic", () => {
		expect(wizardError(new Error("Network Error"))).toEqual({
			field: "connection",
			key: "generic",
		});
	});

	it("sends project errors back to the project step", () => {
		expect(stepForError({ field: "prefix", key: "prefixTaken" })).toBe(
			"review",
		);
		expect(stepForError({ field: "connection", key: "generic" })).toBe(
			"connect",
		);
	});
});

describe("people choices", () => {
	const people: JiraPerson[] = [
		{ account_id: "a", name: "Ana", user_id: "u-ana", user_name: "ana" },
		{ account_id: "b", name: "Bo" },
		{ account_id: "c", name: "Cy", user_id: "u-cy" },
	];

	it("starts from the email matches", () => {
		expect(initialChoices(people)).toEqual({
			a: { id: "u-ana", name: "ana" },
			c: { id: "u-cy", name: "" },
		});
	});

	it("sends only the choices the import wouldn't make itself", () => {
		const choices = {
			...initialChoices(people),
			b: { id: "u-bo", name: "bo" },
			c: { id: "u-other", name: "other" },
		};
		expect(peopleMap(people, choices)).toEqual({ b: "u-bo", c: "u-other" });
		expect(peopleMap(people, initialChoices(people))).toEqual({});
	});
});

describe("cleanPrefix", () => {
	it("keeps capitals and digits, at most 10", () => {
		expect(cleanPrefix("my_ops-team 2026x")).toBe("MYOPSTEAM2");
		expect(cleanPrefix("ops")).toBe("OPS");
	});
});

describe("parseJiraImportSearch", () => {
	const project = "5aa0b19a-50a4-4685-a572-9445cf22906d";
	const importId = "07d8520e-c43e-4485-b3a9-edcc1467a0bf";

	it("keeps a started import's ids", () => {
		expect(parseJiraImportSearch({ project, import: importId })).toEqual({
			project,
			import: importId,
		});
	});

	it("drops anything that isn't a pair of ids", () => {
		expect(parseJiraImportSearch({ project })).toEqual({});
		expect(parseJiraImportSearch({ project, import: "../x" })).toEqual({});
		expect(parseJiraImportSearch({ project: 1, import: importId })).toEqual({});
	});
});
