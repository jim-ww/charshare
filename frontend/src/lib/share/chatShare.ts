import type { Chat, Character, CharacterId, MessageRole } from '$lib/types';
import { firstImageUrl } from '$lib/types/media';
import { getActivePath } from '$lib/state/chats.svelte';
import { isWailsDesktop } from '$lib/wails';
import { callCore } from '$lib/core';

// The desktop build's webview serves its own assets under a custom scheme
// (e.g. `wails://wails.localhost`), not a normal http(s) origin — pasting
// that elsewhere makes the OS/browser treat it as a search query instead of
// a link, since nothing outside the app itself knows how to open it. Share
// links generated from Wails point at the public web build instead of
// `location.origin`, which is only meaningful there. Keep in sync with the
// BASE_PATH the pages.yml workflow builds that deployment with.
const PUBLIC_WEB_APP_URL = 'https://jim-ww.github.io/charshare';

// Matches FormatVersion in core/share/share.go.
export const SHARE_FORMAT_VERSION = 1;

export interface SharedChatMessage {
	role: MessageRole;
	content: string;
	created_at: number;
}

export interface SharedChatData {
	v: typeof SHARE_FORMAT_VERSION;
	chatName: string;
	characterId: CharacterId;
	characterName: string;
	characterImageUrl: string | null;
	userName: string | null;
	messages: SharedChatMessage[];
}

/** Snapshots the currently-active conversation (not the whole branch tree)
 *  plus just enough display info to render standalone — the recipient of a
 *  share link may not have this character (or even an account) so the
 *  viewer can't rely on resolveCharacter()/personas state. Still carries the
 *  real character_id so the bubble's avatar/name link behaves exactly like
 *  the regular chat view when the viewer does have that character. */
export function buildSharedChatData(chat: Chat, character: Character, userName: string | null): SharedChatData {
	return {
		v: SHARE_FORMAT_VERSION,
		chatName: chat.name,
		characterId: character.id,
		characterName: character.name,
		characterImageUrl: firstImageUrl(character.media) ?? null,
		userName,
		messages: getActivePath(chat).map((m) => ({
			role: m.role,
			content: m.content,
			created_at: m.created_at
		}))
	};
}

/** Builds the full copyable share URL, routing around Wails' non-http
 *  origin (see PUBLIC_WEB_APP_URL above) — the one place callers should
 *  assemble this rather than concatenating location.origin themselves.
 *  `resolvedSharedPath` is `resolve('/shared')` from the caller (kept out of
 *  this module so it stays plain-importable from vitest, which can't resolve
 *  `$app/paths` outside a SvelteKit app context). */
export async function buildShareUrl(data: SharedChatData, resolvedSharedPath: string): Promise<string> {
	const query = `?d=${await callCore<string>('share.encode', data)}`;
	if (isWailsDesktop()) return `${PUBLIC_WEB_APP_URL}/shared${query}`;
	return `${location.origin}${resolvedSharedPath}${query}`;
}

/** The address of a published character's page. `resolvedPath` is
 *  `resolve('/characters')`, see buildShareUrl. Matches CharacterLink in
 *  core/share. */
export function buildCharacterUrl(id: CharacterId, resolvedPath: string): string {
	const base = isWailsDesktop() ? `${PUBLIC_WEB_APP_URL}/characters` : `${location.origin}${resolvedPath}`;
	return `${base}/${encodeURIComponent(id).replaceAll('%3A', ':')}`;
}

/** The ID in a link to a character on any copy of the web app, or null. */
export async function characterIdIn(text: string): Promise<CharacterId | null> {
	// All of them have one of these, so other searches needn't wait.
	return (/[/:]/.test(text) && (await callCore<string>('share.characterId', text))) || null;
}

/** Rejects with a CoreError if `encoded` isn't a share link this version can read. */
export function decodeSharedChat(encoded: string): Promise<SharedChatData> {
	return callCore('share.decode', encoded);
}
