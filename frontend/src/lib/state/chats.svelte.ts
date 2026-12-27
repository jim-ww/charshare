import { browser } from '$app/environment';
import type { Chat, ChatId, CharacterId, Message, MessageId, MessageRole, PersonaId } from '$lib/types';
import { run, runAlongside, save } from '$lib/storage';
import { confirmDialogWithExtra } from '$lib/state/confirmDialog.svelte';
import { endStreaming, startStreaming } from '$lib/state/messageStreaming.svelte';
import { notify } from '$lib/state/notifications.svelte';
import type { ImportConflictState } from '$lib/export/importConflict';
import { m } from '$lib/paraglide/messages.js';

/** Chats are local-only, never published to any relay. The Go core owns them
 *  (see core/data/chats.go); this is a copy for the UI to show. */
let chats = $state<Record<ChatId, Chat>>({});
let ready = $state(false);
let initPromise: Promise<void> | null = null;

/** Changes shown already but not saved yet, as they come with every keystroke. */
const unsaved = new Map<ChatId, Partial<Chat>>();
let saveTimer: ReturnType<typeof setTimeout> | undefined;
const SAVE_DELAY_MS = 400;

/** The text so far of messages the AI is writing, saved once they're done. */
const replies = new Map<MessageId, string>();

export function getChats(): Chat[] {
	return Object.values(chats);
}

export function getChat(id: ChatId): Chat | undefined {
	return chats[id];
}

export function isChatsReady(): boolean {
	return ready;
}

/** Timestamp of the most recent activity in `chat` — its own creation, or any
 *  message's last edit — whichever is newest. Used to sort chats (and groups
 *  of a character's chats) by actual recency rather than just `created_at`,
 *  which would otherwise leave a chat pinned at its original position after a
 *  fresh reply or edit. */
export function chatLastMessageAt(chat: Chat): number {
	return Math.max(chat.created_at, ...chat.messages.map((m) => m.updated_at));
}

export function initChats(): Promise<void> {
	if (!browser) return Promise.resolve();
	initPromise ??= (async () => {
		const { chats: list, damaged } = await run<{ chats: Chat[]; damaged: ChatId[] }>('chats.list');
		chats = Object.fromEntries(list.map((chat) => [chat.id, chat]));
		if (damaged.length > 0) notify(m.chats_damaged({ count: damaged.length }), { kind: 'warning', duration: 0 });
		ready = true;
	})();
	return initPromise;
}

/** Shows a chat returned by the core, except for what is newer here. */
function show(chat: Chat): Chat {
	const messages = chat.messages.map((message) => ({ ...message, content: replies.get(message.id) ?? message.content }));
	chats = { ...chats, [chat.id]: { ...chat, messages, ...unsaved.get(chat.id) } };
	return chats[chat.id];
}

async function change(operation: string, input: unknown): Promise<Chat> {
	return show(await save<Chat>(`chats.${operation}`, input));
}

async function update(id: ChatId, fields: Partial<Chat>): Promise<void> {
	await change('update', { id, fields });
}

function updateSoon(id: ChatId, fields: Partial<Chat>): void {
	chats = { ...chats, [id]: { ...chats[id], ...fields } };
	unsaved.set(id, { ...unsaved.get(id), ...fields });
	clearTimeout(saveTimer);
	saveTimer = setTimeout(saveUnsaved, SAVE_DELAY_MS);
}

function saveUnsaved(): void {
	for (const [id, fields] of unsaved) {
		const done = () => {
			if (unsaved.get(id) === fields) unsaved.delete(id);
		};
		save<Chat>('chats.update', { id, fields }).then((chat) => {
			done();
			show(chat);
		}, done);
	}
}

export async function createChat(
	characterId: CharacterId,
	name: string,
	personaId: PersonaId | null = null
): Promise<Chat> {
	return change('create', { characterId, name, personaId });
}

export async function renameChat(id: ChatId, name: string): Promise<void> {
	await update(id, { name });
}

/** Re-points a chat at a different character, for when the original can no
 *  longer be loaded. */
export async function setChatCharacter(id: ChatId, characterId: CharacterId): Promise<void> {
	await update(id, { character_id: characterId });
}

/** Keeps the composer's unsent text across reloads. */
export function setChatDraft(id: ChatId, draft: string): void {
	if (chats[id] && chats[id].draft !== draft) updateSoon(id, { draft });
}

/** The caller clamps the index to the current image count. */
export function setChatImageIndex(id: ChatId, imageIndex: number): void {
	if (chats[id] && chats[id].image_index !== imageIndex) updateSoon(id, { image_index: imageIndex });
}

/** Records which message is being edited, or none. */
export async function setChatEditingMessage(
	id: ChatId,
	messageId: MessageId | null,
	initialDraft = ''
): Promise<void> {
	if (!chats[id]) return;
	const { editing_draft: _, ...rest } = unsaved.get(id) ?? {};
	unsaved.set(id, rest);
	await update(id, { editing_message_id: messageId, editing_draft: messageId ? initialDraft : '' });
}

export function setChatEditingDraft(id: ChatId, draft: string): void {
	if (chats[id] && chats[id].editing_draft !== draft) updateSoon(id, { editing_draft: draft });
}

export async function addChatBackground(id: ChatId, url: string): Promise<void> {
	await change('addBackground', { id, url });
}

export async function removeChatBackground(id: ChatId, url: string): Promise<void> {
	await change('removeBackground', { id, url });
}

export async function setChatActiveBackground(id: ChatId, url: string | null): Promise<void> {
	await update(id, { active_background: url });
}

export async function setChatTtsProvider(id: ChatId, provider: Chat['tts_provider']): Promise<void> {
	await update(id, { tts_provider: provider });
}

export async function setChatTtsVoice(id: ChatId, voiceId: Chat['tts_voice_id']): Promise<void> {
	await update(id, { tts_voice_id: voiceId });
}

export async function setChatTtsPitch(id: ChatId, pitch: number): Promise<void> {
	await update(id, { tts_pitch: pitch });
}

export async function setChatTtsSpeed(id: ChatId, speed: number): Promise<void> {
	await update(id, { tts_speed: speed });
}

export async function deleteChat(id: ChatId): Promise<void> {
	unsaved.delete(id);
	await save('chats.delete', id);
	const { [id]: _removed, ...rest } = chats;
	chats = rest;
}

export async function deleteAllChats(): Promise<void> {
	unsaved.clear();
	await save('chats.deleteAll');
	chats = {};
}

export function exportChat(id: ChatId): Promise<string> {
	return run('chats.export', id);
}

/** Adds a previously exported chat as a new one. */
export async function importChat(
	characterId: CharacterId,
	json: string,
	personaId: PersonaId | null = null
): Promise<Chat> {
	return show(await run<Chat>('chats.import', { characterId, json, personaId }));
}

/** Restores a chat from a data backup under its original id, asking the user
 *  if a different chat with that id exists. */
export async function restoreChat(
	chat: Chat,
	options: { conflict?: ImportConflictState } = {}
): Promise<'added' | 'updated' | 'skipped'> {
	type Result = 'added' | 'updated' | 'skipped' | 'conflict';
	const restore = (replace: boolean) => run<Result>('chats.restore', { item: chat, replace });
	let result = await restore(options.conflict?.replaceAll ?? false);
	if (result === 'conflict') {
		const choice = await confirmDialogWithExtra({
			title: m.import_conflict_title(),
			message: m.chats_restore_conflict_message({ name: chats[chat.id]?.name ?? chat.name }),
			confirmLabel: m.import_conflict_replace(),
			extraLabel: m.import_conflict_replace_all()
		});
		if (choice === 'cancel') return 'skipped';
		if (choice === 'extra' && options.conflict) options.conflict.replaceAll = true;
		result = await restore(true);
	}
	if (result === 'conflict') return 'skipped';
	if (result !== 'skipped') {
		unsaved.delete(chat.id);
		await update(chat.id, {}); // read it back with missing fields filled in
	}
	return result;
}

/** Walks the chat's active_child pointers from root_id to the leaf,
 *  returning the currently-selected linear conversation — what's rendered
 *  and what's sent to the model. All other messages in chat.messages belong
 *  to branches regenerated away from (see getSiblings/switchBranch). */
export function getActivePath(chat: Chat): Message[] {
	if (chat.root_id === null) return [];
	const byId = new Map(chat.messages.map((m) => [m.id, m]));
	const path: Message[] = [];
	let current: MessageId | undefined = chat.root_id;
	while (current !== undefined) {
		const message = byId.get(current);
		if (!message) break;
		path.push(message);
		current = chat.active_child[current];
	}
	return path;
}

/** All messages sharing the same parent as the given one, oldest first —
 *  the alternate "routes" at that point in the tree, including the message
 *  itself. A message regenerated only once returns just itself. */
export function getSiblings(chat: Chat, messageId: MessageId): Message[] {
	const message = chat.messages.find((m) => m.id === messageId);
	if (!message) return [];
	return chat.messages
		.filter((m) => m.parent_id === message.parent_id)
		.sort((a, b) => a.created_at - b.created_at);
}

/** Makes `messageId` the active branch at its position in the tree. */
export async function switchBranch(chatId: ChatId, messageId: MessageId): Promise<void> {
	await change('switchBranch', { chatId, messageId });
}

/** Appends a message to the visible conversation, or, given a `parentId`, adds
 *  an alternative branch there and switches to it. */
export async function addMessage(
	chatId: ChatId,
	role: MessageRole,
	content: string,
	parentId?: MessageId | null
): Promise<Message> {
	const { chat, message } = await save<{ chat: Chat; message: Message }>('chats.addMessage', {
		chatId, role, content, parentId: parentId === null ? '' : parentId
	});
	show(chat);
	return message;
}

/** Rewrites a message in place. */
export async function updateMessageContent(chatId: ChatId, messageId: MessageId, content: string): Promise<void> {
	await change('setMessage', { chatId, messageId, content });
}

/** Runs one of the core's operations that add an AI reply, and shows the reply
 *  as it's written. */
export async function receiveReply(
	operation: string,
	input: { chatId: ChatId; [field: string]: unknown },
	signal?: AbortSignal
): Promise<void> {
	const { chatId } = input;
	// Fails if the chat was deleted in the meantime.
	const refresh = () => run<Chat>('chats.get', chatId).then(show, () => {});
	let id: MessageId | null = null;
	let original = '';
	let finished = false;

	function onEvent({ messageId, content }: { messageId: MessageId; content: string }): void {
		if (finished) return; // the desktop app may deliver events late
		replies.set(messageId, content);
		if (id === null) {
			id = messageId;
			original = content;
			startStreaming(id);
			void refresh();
		} else if (chats[chatId]) {
			show(chats[chatId]);
		}
	}

	let unsavedText = false;
	try {
		await runAlongside(operation, input, { signal, onEvent });
	} catch (error) {
		// It only fails after receiving text if that couldn't be saved. The text
		// stays visible, so the user can still copy it.
		unsavedText = id !== null && replies.get(id) !== original;
		throw error;
	} finally {
		finished = true;
		if (!unsavedText) {
			if (id !== null) replies.delete(id);
			await refresh();
		}
		if (id !== null) endStreaming(id);
	}
}

/** Adds the new text as an alternative branch and switches to it. Returns
 *  nothing if the text didn't change. */
export async function editMessage(chatId: ChatId, messageId: MessageId, content: string): Promise<Message | undefined> {
	const { chat, message } = await save<{ chat: Chat; message: Message | null }>('chats.editMessage', {
		chatId, messageId, content
	});
	show(chat);
	return message ?? undefined;
}

/** Deletes a single message, keeping its replies. */
export async function deleteMessage(chatId: ChatId, messageId: MessageId): Promise<void> {
	await change('deleteMessage', { chatId, messageId });
}

export function __setChatsForTests(next: Record<ChatId, Chat>): void {
	chats = next;
	ready = true;
	unsaved.clear();
	void run('storage.set', { key: 'charshare:chats', value: next });
}
