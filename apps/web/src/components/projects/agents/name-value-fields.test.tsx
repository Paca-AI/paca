import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import { renderWithQueries } from "@/test/render-with-queries";
import {
	NameValueFields,
	type NameValueRow,
	parseNameValueLines,
	rowsToValues,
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
	});

	it("pastes a plain name as it is", async () => {
		const user = userEvent.setup();
		renderWithQueries(<Harness />);

		await user.click(screen.getByRole("button", { name: "Add variable" }));
		await user.paste("TOKEN");

		expect(screen.getByLabelText("Name")).toHaveValue("TOKEN");
	});
});
