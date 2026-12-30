import { browser } from '$app/environment';
import type { Chat, ChatId, ChatSummary, CharacterId, Message, MessageId, MessageRole, PersonaId } from '$lib/types';
import { run, runAlongside, save } from '$lib/storage';
import { endStreaming, isMessageStreaming, startStreaming } from '$lib/state/messageStreaming.svelte';
import { notify } from '$lib/state/notifications.svelte';
import { m } from '$lib/paraglide/messages.js';

/** Chats are local-only, never published to any relay. The Go core owns them
 *  (see core/data/chats.go); this is a copy for the UI to show. Raw, as proxies
 *  make long chats slow, so a chat has to be replaced to show a change.
 *
 *  All chats are here without their messages, */
let summaries = $state.raw<Record<ChatId, ChatSummary>>({});
/** and the last used ones with them, so that switching between them is instant. */
let chats = $state.raw<Record<ChatId, Chat>>({});
const MAX_KEPT = 4;
let openId: ChatId | null = null;
/** Why a chat couldn't be opened. */
let failures = $state.raw<Record<ChatId, string>>({});
let ready = $state(false);
let initPromise: Promise<void> | null = null;

/** Changes shown already but not saved yet, as they come with every keystroke. */
const unsaved = new Map<ChatId, Partial<Chat>>();
let saveTimer: ReturnType<typeof setTimeout> | undefined;
const SAVE_DELAY_MS = 400;

/** The text so far of a message the AI is writing, saved once it's done. Only
 *  what shows this message follows it, as it changes many times a second. */
class Reply {
	content = $state('');
}
const replies = new Map<MessageId, Reply>();

export function getChats(): ChatSummary[] {
	return Object.values(summaries);
}

export function getChatSummary(id: ChatId): ChatSummary | undefined {
	return summaries[id];
}

/** The whole chat, if it's loaded, see openChat. */
export function getChat(id: ChatId): Chat | undefined {
	return chats[id];
}

export function getChatError(id: ChatId): string | undefined {
	return failures[id];
}

export function isChatsReady(): boolean {
	return ready;
}

/** Like Summary in core/data. */
function summaryOf(chat: Chat): ChatSummary {
	const { messages, root_id: _root, active_child: _child, ...rest } = chat;
	return {
		...rest,
		message_count: messages.length,
		shown_count: getActivePath(chat).length,
		last_activity: Math.max(chat.created_at, treeOf(chat).lastUpdate)
	};
}

/** The text of a message, also while the AI is writing it. */
export function messageText(message: Message): string {
	return (isMessageStreaming(message.id) && replies.get(message.id)?.content) || message.content;
}

export function initChats(): Promise<void> {
	if (!browser) return Promise.resolve();
	initPromise ??= reloadChats().then((damaged) => {
		if (damaged.length > 0) notify(m.chats_damaged({ count: damaged.length }), { kind: 'warning', duration: 0 });
		ready = true;
	});
	return initPromise;
}

/** Returns the IDs of chats that can't be read. */
export async function reloadChats(): Promise<ChatId[]> {
	const { chats: list, damaged } = await run<{ chats: ChatSummary[]; damaged: ChatId[] }>('chats.summaries');
	summaries = Object.fromEntries(list.map((chat) => [chat.id, Object.assign(chat, unsaved.get(chat.id))]));
	chats = openId !== null && summaries[openId] && chats[openId] ? { [openId]: chats[openId] } : {};
	if (openId !== null && chats[openId]) await openChat(openId);
	return damaged;
}

/** Loads a chat with its messages. One that is kept is shown meanwhile. */
export async function openChat(id: ChatId): Promise<void> {
	openId = id;
	try {
		show(await loadChat(id));
		const { [id]: _solved, ...rest } = failures;
		failures = rest;
	} catch (error) {
		failures = { ...failures, [id]: error instanceof Error ? error.message : String(error) };
	}
}

export function loadChat(id: ChatId): Promise<Chat> {
	return run<Chat>('chats.get', id);
}

/** Forgets the chats that were changed or opened longest ago. */
function keep(chat: Chat): void {
	const { [chat.id]: _old, ...others } = chats;
	const rest = Object.values(others);
	let excess = rest.length + 1 - MAX_KEPT;
	const kept = rest.filter(({ id }) => id === openId || excess-- <= 0);
	chats = Object.fromEntries([...kept, chat].map((chat) => [chat.id, chat]));
	summaries = { ...summaries, [chat.id]: summaryOf(chat) };
}

/** Keeps what is newer here than in the core. */
function withUnsaved(chat: Chat): Chat {
	for (const message of replies.size > 0 ? chat.messages : []) {
		message.content = replies.get(message.id)?.content ?? message.content;
	}
	return Object.assign(chat, unsaved.get(chat.id));
}

/** Keeps the objects of messages that are the same, so that only the others
 *  are rendered again. */
function show(received: Chat): Chat {
	const chat = withUnsaved(received);
	const old = chats[chat.id];
	if (old) {
		const { byId } = treeOf(old);
		chat.messages = chat.messages.map((message) => {
			const shown = byId.get(message.id);
			return shown && sameFields(shown, message) ? shown : message;
		});
		if (sameItems(old.messages, chat.messages)) chat.messages = old.messages;
		if (sameChat(old, chat)) return old;
	}
	keep(chat);
	return chat;
}

function sameFields(a: object, b: object): boolean {
	const [x, y] = [a, b] as Record<string, unknown>[];
	const names = Object.keys(x);
	return names.length === Object.keys(y).length && names.every((name) => x[name] === y[name]);
}

const sameItems = (a: unknown[], b: unknown[]) => a.length === b.length && a.every((item, i) => item === b[i]);

function sameChat(a: Chat, b: Chat): boolean {
	const { messages, active_child, ...rest } = a;
	const { messages: otherMessages, active_child: otherChild, ...otherRest } = b;
	return (
		messages === otherMessages &&
		sameFields(active_child, otherChild) &&
		JSON.stringify(rest) === JSON.stringify(otherRest)
	);
}

async function change(operation: string, input: unknown): Promise<Chat> {
	return show(await save<Chat>(`chats.${operation}`, input));
}

async function update(id: ChatId, fields: Partial<Chat>): Promise<void> {
	await change('update', { id, fields });
}

function saveSoon(id: ChatId, fields: Partial<Chat>): void {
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

/** Changes who the user plays in a chat, also in its earlier messages. */
export async function setChatPersona(id: ChatId, personaId: PersonaId): Promise<void> {
	await update(id, { persona_id: personaId });
}

/** Re-points a chat at a different character, for when the original can no
 *  longer be loaded. */
export async function setChatCharacter(id: ChatId, characterId: CharacterId): Promise<void> {
	await update(id, { character_id: characterId });
}

/** Keeps text that is being typed. The text box has it already, so nothing
 *  else is told, which would be slow in long chats. */
function keepText(id: ChatId, field: 'draft' | 'editing_draft', text: string): void {
	const chat = chats[id];
	if (!chat || chat[field] === text) return;
	chat[field] = text;
	saveSoon(id, { [field]: text });
}

/** Keeps the composer's unsent text across reloads. */
export const setChatDraft = (id: ChatId, draft: string): void => keepText(id, 'draft', draft);

/** The caller clamps the index to the current image count. */
export function setChatImageIndex(id: ChatId, imageIndex: number): void {
	if (!summaries[id] || summaries[id].image_index === imageIndex) return;
	summaries = { ...summaries, [id]: { ...summaries[id], image_index: imageIndex } };
	if (chats[id]) chats = { ...chats, [id]: { ...chats[id], image_index: imageIndex } };
	saveSoon(id, { image_index: imageIndex });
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

export const setChatEditingDraft = (id: ChatId, draft: string): void => keepText(id, 'editing_draft', draft);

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
	const { [id]: _summary, ...others } = summaries;
	summaries = others;
}

export async function deleteAllChats(): Promise<void> {
	unsaved.clear();
	await save('chats.deleteAll');
	chats = {};
	summaries = {};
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

/** What is looked up for every message, so that it isn't searched each time. */
interface Tree {
	byId: Map<MessageId, Message>;
	/** Oldest first. */
	children: Map<MessageId | null, Message[]>;
	lastUpdate: number;
}

const trees = new WeakMap<Message[], Tree>();
const paths = new WeakMap<Chat, Message[]>();

function treeOf({ messages }: Chat): Tree {
	let tree = trees.get(messages);
	if (!tree) {
		tree = { byId: new Map(), children: new Map(), lastUpdate: 0 };
		for (const message of messages) {
			tree.byId.set(message.id, message);
			const siblings = tree.children.get(message.parent_id);
			if (siblings) siblings.push(message);
			else tree.children.set(message.parent_id, [message]);
			tree.lastUpdate = Math.max(tree.lastUpdate, message.updated_at);
		}
		for (const siblings of tree.children.values()) siblings.sort((a, b) => a.created_at - b.created_at);
		trees.set(messages, tree);
	}
	return tree;
}

/** Walks the chat's active_child pointers from root_id to the leaf,
 *  returning the currently-selected linear conversation — what's rendered
 *  and what's sent to the model. All other messages in chat.messages belong
 *  to branches regenerated away from (see getSiblings/switchBranch). */
export function getActivePath(chat: Chat): Message[] {
	let path = paths.get(chat);
	if (!path) {
		const { byId } = treeOf(chat);
		path = [];
		let message = chat.root_id === null ? undefined : byId.get(chat.root_id);
		while (message) {
			path.push(message);
			message = byId.get(chat.active_child[message.id]);
		}
		paths.set(chat, path);
	}
	return path;
}

/** How many messages the visible conversation has, in words. */
export function describeMessageCount({ shown_count: count }: ChatSummary): string {
	return count === 1 ? m.chat_message_count_one() : m.chat_message_count({ count: String(count) });
}

/** All messages sharing the same parent as the given one, oldest first —
 *  the alternate "routes" at that point in the tree, including the message
 *  itself. A message regenerated only once returns just itself. */
export function getSiblings(chat: Chat, messageId: MessageId): Message[] {
	const { byId, children } = treeOf(chat);
	const message = byId.get(messageId);
	return message ? children.get(message.parent_id)! : [];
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
	const refresh = () => loadChat(chatId).then(show, () => {});
	let id: MessageId | null = null;
	let original = '';
	let finished = false;

	function onEvent({ messageId, content }: { messageId: MessageId; content: string }): void {
		if (finished) return; // the desktop app may deliver events late
		const reply = replies.get(messageId) ?? new Reply();
		reply.content = content;
		replies.set(messageId, reply);
		if (id === null) {
			id = messageId;
			original = content;
			startStreaming(id);
			void refresh();
		} else if (chats[chatId]) {
			const message = treeOf(chats[chatId]).byId.get(id);
			if (message) message.content = content; // shown by messageText
		}
	}

	let unsavedText = false;
	try {
		await runAlongside(operation, input, { signal, onEvent });
	} catch (error) {
		// It only fails after receiving text if that couldn't be saved. The text
		// stays visible, so the user can still copy it.
		unsavedText = id !== null && replies.get(id)?.content !== original;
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
	summaries = Object.fromEntries(Object.values(next).map((chat) => [chat.id, summaryOf(chat)]));
	failures = {};
	openId = null;
	ready = true;
	unsaved.clear();
	void run('storage.set', { key: 'charshare:chats', value: next });
}
