import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import { renderWithQueries } from "@/test/render-with-queries";
import {
	NameValueFields,
	type NameValueRow,
	parseNameValueLines,
	rowsProblem,
	rowsToValues,
	savedRows,
} from "./name-value-fields";

describe("parseNameValueLines", () => {
	it("reads one header per line and keeps colons inside a value", () => {
		expect(
			parseNameValueLines(
				"Authorization: Bearer abc\r\nX-Origin: https://a.example",
				"header",
			),
		).toEqual([
			["Authorization", "Bearer abc"],
			["X-Origin", "https://a.example"],
		]);
	});

	it("skips blank lines and lines without a name", () => {
		expect(
			parseNameValueLines("\nAuthorization\n: orphan\nX-Key: 1\n", "header"),
		).toEqual([["X-Key", "1"]]);
	});

	it("reads NAME=value lines without the quotes around a value", () => {
		expect(
			parseNameValueLines('TOKEN="a b"\nDSN=postgres://u:p@h/db?x=1', "env"),
		).toEqual([
			["TOKEN", "a b"],
			["DSN", "postgres://u:p@h/db?x=1"],
		]);
	});
});

describe("parseNameValueLines on lines that are not plain pairs", () => {
	it("drops a leading export and skips comments", () => {
		expect(
			parseNameValueLines("# OLD=1\nexport TOKEN=abc\n  # note", "env"),
		).toEqual([["TOKEN", "abc"]]);
	});

	it.each([
		"c2VjcmV0",
		"c2VjcmV0cw=",
		"c2VjcmV0czE==",
		"c2VjcmV0czE==\n",
	])("does not take a pasted token for a name (%j)", (token) => {
		expect(parseNameValueLines(token, "env")).toEqual([]);
	});

	it("keeps an empty value between other lines, but not the end of a key", () => {
		expect(
			parseNameValueLines("TOKEN=\nREGION=eu\nc2VjcmV0czE==", "env"),
		).toEqual([
			["TOKEN", ""],
			["REGION", "eu"],
		]);
	});
});

describe("rowsProblem", () => {
	const typed = (name: string): NameValueRow => ({
		id: -1,
		name,
		value: "x",
		saved: false,
	});

	it("refuses a new variable name the shell would not take", () => {
		expect(rowsProblem([typed("c2VjcmV0czE==")], "env")?.reason).toBe(
			"invalidName",
		);
		expect(rowsProblem([typed("TOKEN_2")], "env")).toBeNull();
		expect(rowsProblem([typed("X-Api-Key")], "header")).toBeNull();
	});

	it("leaves a saved name alone, whatever it is", () => {
		const rows = savedRows({ "my-var": "***" });
		expect(rowsProblem(rows, "env")).toBeNull();
		expect(rowsToValues(rows)).toEqual({ "my-var": "***" });
	});

	it("compares the names as they are sent", () => {
		const rows = savedRows({ " TOKEN": "***" });
		expect(rowsProblem([...rows, typed("TOKEN ")], "env")).toBeNull();
		expect(
			rowsProblem([...savedRows({ TOKEN: "***" }), typed("TOKEN ")], "env"),
		).toEqual({ reason: "duplicate", name: "TOKEN" });
	});
});

describe("NameValueFields", () => {
	function Harness() {
		const [rows, setRows] = useState<NameValueRow[]>([]);
		return (
			<>
				<NameValueFields kind="env" rows={rows} onChange={setRows} />
				<output>{JSON.stringify(rowsToValues(rows))}</output>
			</>
		);
	}

	it("fills in a row for every line pasted into a name field", async () => {
		const user = userEvent.setup();
		renderWithQueries(<Harness />);

		await user.click(screen.getByRole("button", { name: "Add variable" }));
		expect(screen.getByLabelText("Name")).toHaveFocus();
		await user.paste("TOKEN=abc\nREGION=eu");

		expect(screen.getByText('{"TOKEN":"abc","REGION":"eu"}')).toBeVisible();
		const [first] = screen.getAllByLabelText("Name");
		expect(first).toHaveValue("TOKEN");
		expect(first).toHaveFocus();
	});

	it("says why a pasted token is not a name", async () => {
		const user = userEvent.setup();
		renderWithQueries(<Harness />);

		await user.click(screen.getByRole("button", { name: "Add variable" }));
		await user.paste("c2VjcmV0czE==");

		expect(
			screen.getByText(/only letters, digits and underscores/),
		).toBeInTheDocument();
	});

	it("pastes a plain name as it is", async () => {
		const user = userEvent.setup();
		renderWithQueries(<Harness />);

		await user.click(screen.getByRole("button", { name: "Add variable" }));
		await user.paste("TOKEN");

		expect(screen.getByLabelText("Name")).toHaveValue("TOKEN");
	});
});
