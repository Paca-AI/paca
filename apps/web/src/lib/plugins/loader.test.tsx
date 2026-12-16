import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import type { PluginRegistration } from "@/lib/plugin-api";
import { RemoteComponent } from "./loader";

// Tiny federation containers exercise the real lazy loader without a network.
function entry(brokenModule: string) {
	const source = `
		export function init() {}
		export function get(name) {
			if (name === ${JSON.stringify(brokenModule)}) throw new Error("Plugin failed");
			return () => ({ default: ({ label }) => label });
		}
	`;
	return `data:text/javascript,${encodeURIComponent(source)}`;
}

const broken: PluginRegistration = {
	pluginUUID: "time",
	pluginId: "com.example.time",
	pluginName: "Time",
	label: "Time",
	remoteEntryUrl: entry("./Page"),
	component: "Page",
	order: 0,
};

it.each([
	[
		"another plugin with the same component name",
		{ remoteEntryUrl: entry("") },
	],
	["another component in the same plugin", { component: "Dashboard" }],
] as const)("recovers when switching to %s", async (_, change) => {
	const { rerender } = render(
		<RemoteComponent registration={broken} fallback="Time failed" />,
		{ onCaughtError: () => {} },
	);
	expect(await screen.findByText("Time failed")).toBeInTheDocument();

	rerender(
		<RemoteComponent
			registration={{ ...broken, ...change }}
			componentProps={{ label: "Dashboard loaded" }}
			fallback="Dashboard failed"
		/>,
	);
	expect(await screen.findByText("Dashboard loaded")).toBeInTheDocument();
});

it("preserves the mounted component when only its props change", async () => {
	const registration = { ...broken, component: "Form" };
	const { rerender } = render(
		<RemoteComponent
			registration={registration}
			componentProps={{ label: <input aria-label="Draft" /> }}
		/>,
	);
	const input = await screen.findByRole("textbox", { name: "Draft" });

	rerender(
		<RemoteComponent
			registration={{ ...registration }}
			componentProps={{ label: <input aria-label="Edited draft" /> }}
		/>,
	);
	expect(screen.getByRole("textbox", { name: "Edited draft" })).toBe(input);
});
