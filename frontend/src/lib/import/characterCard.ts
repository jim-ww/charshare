/** TavernAI/SillyTavern character cards (V1 and V2), as JSON or inside a PNG. */
import { base64ToBytes, bytesToBase64 } from '$lib/base64';
import { callCore } from '$lib/core';
import type { Character, CharacterFields } from '$lib/types';

type CharacterCardDraft = Omit<CharacterFields, 'id' | 'version' | 'forked_from' | 'media'>;

export function parseTavernCardJson(json: string): Promise<CharacterCardDraft> {
	return callCore('card.parseJSON', json);
}

export function parseTavernCardPng(bytes: Uint8Array): Promise<CharacterCardDraft> {
	return callCore('card.parsePNG', bytesToBase64(bytes));
}

/** Embeds `character` as a V2 card, replacing any card already in the PNG. */
export async function embedTavernCardInPng(
	pngBytes: Uint8Array,
	character: Character
): Promise<Uint8Array<ArrayBuffer>> {
	const image = bytesToBase64(pngBytes);
	return base64ToBytes(await callCore<string>('card.embedPNG', { image, card: character }));
}
