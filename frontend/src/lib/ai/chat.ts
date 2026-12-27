/** Replies from the AI. The Go core writes the prompts, sends the requests and
 *  saves the result (see core/ai). A canceled reply keeps what has arrived. */
import type { Character, Chat, MessageId } from '$lib/types';
import { receiveReply } from '$lib/state/chats.svelte';
import { runAlongside } from '$lib/storage';

interface Options {
	signal?: AbortSignal;
}

/** The fields of a character that the model gets to see. */
export function promptFields({ system_prompt, personality, scenario, example_dialogues }: Character) {
	return { system_prompt, personality, scenario, example_dialogues };
}

export function sendMessage(chat: Chat, character: Character, content: string, options: Options = {}): Promise<void> {
	return receiveReply('ai.send', { chatId: chat.id, character: promptFields(character), content }, options.signal);
}

/** Lets the character speak again without a new message from the user. */
export function continueChat(chat: Chat, character: Character, options: Options = {}): Promise<void> {
	return receiveReply('ai.continue', { chatId: chat.id, character: promptFields(character) }, options.signal);
}

/** Adds an alternative reply, keeping the old one and what follows it. */
export function regenerateMessage(
	chat: Chat,
	character: Character,
	messageId: MessageId,
	options: Options = {}
): Promise<void> {
	return receiveReply('ai.regenerate', { chatId: chat.id, character: promptFields(character), messageId }, options.signal);
}

/** Continues a reply that stopped too early. */
export function continueMessage(
	chat: Chat,
	character: Character,
	messageId: MessageId,
	options: Options = {}
): Promise<void> {
	return receiveReply('ai.extend', { chatId: chat.id, character: promptFields(character), messageId }, options.signal);
}

/** Replaces a message of the user as a new branch, and gets a reply to it.
 *  Unchanged text only gets a new reply. */
export function editUserMessage(
	chat: Chat,
	character: Character,
	messageId: MessageId,
	content: string,
	options: Options = {}
): Promise<void> {
	return receiveReply('ai.resend', { chatId: chat.id, character: promptFields(character), messageId, content }, options.signal);
}

/** Writes the user's next message, for them to review before sending. */
export function generateUserDraft(chat: Chat, character: Character, options: Options = {}): Promise<string> {
	return runAlongside('ai.draft', { chatId: chat.id, character: promptFields(character) }, options);
}
