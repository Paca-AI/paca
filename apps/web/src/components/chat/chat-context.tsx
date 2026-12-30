import { createContext, useContext } from "react";

/** How the thread's permission requests are answered. */
export type ChatPermissions = {
	/** False for a viewer who may only watch. */
	canAnswer: boolean;
	/** Rejects when the answer was not accepted. */
	answer: (requestId: string, optionId: string) => Promise<void>;
	/** The name of the person who answered, once it is known. */
	nameOf: (id: string) => string | undefined;
};

export type ChatContextValue = {
	/** The agent is mid-turn. */
	isRunning: boolean;
	/** Id of the newest message, for "only the latest question is answerable". */
	lastMessageId: string | undefined;
	/** Sends `text` as the user's next message. */
	send: (text: string) => Promise<void> | void;
	/** Left out by a thread whose agent never asks for permission. */
	permissions?: ChatPermissions | undefined;
};

const ChatContext = createContext<ChatContextValue | null>(null);

export const ChatProvider = ChatContext.Provider;

export function useChat(): ChatContextValue {
	const value = useContext(ChatContext);
	if (!value) throw new Error("useChat must be used inside <Thread>");
	return value;
}
