import { describeAiError } from '$lib/ai/errors';
import { getPreferences, reloadPreferences } from '$lib/state/preferences.svelte';
import { setChatGenerationError } from '$lib/state/chatGenerationError.svelte';
import type { ChatId } from '$lib/types';

/** Which chats currently have a completion in flight, and the AbortController
 *  that can cancel it — shared across every entry point that can start a
 *  generation for a chat (a direct send/continue in ChatComposer, or a
 *  regenerate/continue/edit-and-resend from any ChatBubble), so the "Stop"
 *  affordance works no matter which one kicked things off, and only one can
 *  run per chat at a time. */
let controllers = $state<Record<ChatId, AbortController>>({});

export function isChatGenerating(chatId: ChatId): boolean {
	return chatId in controllers;
}

/** Registers a new in-flight generation for `chatId` and returns its
 *  AbortController — callers pass `.signal` to whatever streams the
 *  completion, then must call `endChatGeneration` when it settles. */
export function startChatGeneration(chatId: ChatId): AbortController {
	const controller = new AbortController();
	controllers = { ...controllers, [chatId]: controller };
	return controller;
}

export function endChatGeneration(chatId: ChatId): void {
	if (!(chatId in controllers)) return;
	const next = { ...controllers };
	delete next[chatId];
	controllers = next;
}

export function stopChatGeneration(chatId: ChatId): void {
	controllers[chatId]?.abort();
}

/** Runs an AI request for a chat unless one is running already. Failures are
 *  shown at the composer. Returns whether it finished. */
export async function runChatGeneration(chatId: ChatId, request: (signal: AbortSignal) => Promise<void>): Promise<boolean> {
	if (isChatGenerating(chatId)) return false;
	const { signal } = startChatGeneration(chatId);
	setChatGenerationError(chatId, null);
	try {
		await request(signal);
		if (!getPreferences().aiConfigured) void reloadPreferences().catch(console.error); // the core has noted that it works
		return true;
	} catch (error) {
		if (!(error instanceof DOMException && error.name === 'AbortError')) {
			setChatGenerationError(chatId, describeAiError(error, getPreferences().provider));
		}
		return false;
	} finally {
		endChatGeneration(chatId);
	}
}
