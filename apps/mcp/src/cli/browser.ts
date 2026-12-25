import { spawn } from "node:child_process";
import { once } from "node:events";
import { CliError } from "./errors.js";

/** Opens an address in the user's browser. */
export async function openInBrowser(url: string): Promise<void> {
	const [command, ...args] =
		process.platform === "darwin"
			? ["open"]
			: process.platform === "win32"
				? ["rundll32", "url.dll,FileProtocolHandler"]
				: ["xdg-open"];
	const opener = spawn(command, [...args, url], {
		stdio: "ignore",
		detached: true,
	});
	opener.unref();
	try {
		await once(opener, "spawn");
	} catch {
		throw new CliError(`Could not start a browser. The address is ${url}`);
	}
}
