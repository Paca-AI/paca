import { PacaAPIError } from "../api/request.js";
import { EXIT, UnreachableError } from "./state.js";

/** An error the user can act on: a message and the exit code that goes with it. */
export class CliError extends Error {
	constructor(
		message: string,
		readonly exitCode: number = EXIT.error,
	) {
		super(message);
		this.name = "CliError";
	}
}

/** The message and exit code for anything a command threw. */
export function describeError(err: unknown): {
	message: string;
	exitCode: number;
} {
	if (err instanceof CliError)
		return { message: err.message, exitCode: err.exitCode };
	if (err instanceof PacaAPIError) return describeAPIError(err);
	if (err instanceof UnreachableError)
		return { message: err.message, exitCode: EXIT.unreachable };
	if (err instanceof TypeError && /fetch failed/i.test(err.message))
		return describeError(new UnreachableError(err));
	// What fetch throws when the connection closes in the middle of an answer.
	if (err instanceof TypeError && err.message === "terminated")
		return {
			message:
				"The connection to the Paca server broke off in the middle of its answer. If you were changing something, check whether it was saved before you try again.",
			exitCode: EXIT.unreachable,
		};
	if (err instanceof Error && err.name === "TimeoutError")
		return {
			message: "The Paca server did not answer in time. Try again later.",
			exitCode: EXIT.unreachable,
		};
	return {
		message: err instanceof Error ? err.message : String(err),
		exitCode: EXIT.error,
	};
}

function describeAPIError(err: PacaAPIError) {
	if (err.status === 401)
		return {
			message: `Paca refused the API key: ${err.message}. Sign in with a new key: paca auth login`,
			exitCode: EXIT.notSignedIn,
		};
	if (err.status === 412)
		return {
			message:
				"Someone else keeps changing this at the same time, so nothing was saved. Run the command again.",
			exitCode: EXIT.conflict,
		};
	return {
		// Without a code it is not Paca's own error but, say, a proxy's page.
		message: err.code
			? err.message
			: `The server answered HTTP ${err.status} without a Paca error message.`,
		exitCode: EXIT.error,
	};
}
