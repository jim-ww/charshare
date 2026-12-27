/** Files and requests that characters come from (see core/card). */
import { base64ToBytes, bytesToBase64 } from '$lib/base64';
import { callCore } from '$lib/core';
import type { Character, CharacterDraft } from '$lib/types';
import type { MessageRole } from '$lib/types/chat';

/** Reads a character exported by this app, or a card. It becomes a new
 *  character. */
export function parseCharacterFile(bytes: Uint8Array): Promise<CharacterDraft> {
	return callCore('card.parseFile', bytesToBase64(bytes));
}

export interface SiteChat {
	draft: CharacterDraft;
	history: { role: MessageRole; content: string }[];
}

/** Reads what a chat site sent to the import server. Rejects if there is no
 *  chat in it. */
export async function parseSiteChat(body: string): Promise<SiteChat> {
	const { card, history } = await callCore<{ card: CharacterDraft; history: SiteChat['history'] }>('card.parseSiteChat', body);
	return { draft: { ...card, media: [] }, history };
}

/** Embeds `character` as a V2 card, replacing any card already in the PNG. */
export async function embedTavernCardInPng(
	pngBytes: Uint8Array,
	character: Character
): Promise<Uint8Array<ArrayBuffer>> {
	const image = bytesToBase64(pngBytes);
	return base64ToBytes(await callCore<string>('card.embedPNG', { image, card: character }));
}
