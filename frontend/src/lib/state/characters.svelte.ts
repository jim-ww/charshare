import { browser } from '$app/environment';
import type { Character, CharacterDraft, CharacterId } from '$lib/types';
import { firstImageUrl } from '$lib/types/media';
import { run, runAlongside, watch } from '$lib/storage';
import { initAuth } from '$lib/state/auth.svelte';
import { embedTavernCardInPng } from '$lib/import/characterCard';

/** The user's own characters. The Go core owns them (see
 *  core/social/characters.go); this is a copy for the UI to show. */
interface OwnCharacter {
	id: CharacterId;
	published: boolean;
	/** Whether to publish it again when relays lose it. */
	keepPublished: boolean;
	/** null for a published one that hasn't been found yet. */
	character: Character | null;
}

// Raw, as proxies make going through long lists slow. So it has to be replaced,
// not changed.
let own = $state.raw<Record<CharacterId, OwnCharacter>>({});
let ready = $state(false);
let initPromise: Promise<void> | null = null;

const shown = $derived(
	Object.values(own)
		.map(({ character }) => character)
		.filter((character) => character !== null)
);

export const getMyCharacters = (): Character[] => shown;
export const getMyCharacter = (id: CharacterId): Character | undefined => own[id]?.character ?? undefined;
export const isCharactersReady = (): boolean => ready;

export function isCharacterInMyCharacters(id: CharacterId): boolean {
	return Boolean(own[id]?.character);
}

/** False for characters of others, which only exist because they're published. */
export function isCharacterLocalOnly(id: CharacterId): boolean {
	return own[id]?.published === false;
}

export function isKeepPublished(id: CharacterId): boolean {
	return own[id]?.keepPublished ?? false;
}

function show(entry: OwnCharacter): Character {
	own = { ...own, [entry.id]: entry };
	return entry.character!;
}

/** Shows a version that was just received, which the core has saved. */
export function showPublished(character: Character): void {
	const entry = own[character.id];
	if (entry?.published && character.updated_at > (entry.character?.updated_at ?? 0)) show({ ...entry, character });
}

export async function reloadCharacters(): Promise<void> {
	const list = await run<OwnCharacter[]>('characters.list');
	own = Object.fromEntries(list.map((entry) => [entry.id, entry]));
	ready = true;
}

/** Gets changes from relays, and publishes again what they have lost. */
async function sync(): Promise<void> {
	try {
		await watch('characters.sync', null, { onEvent: show });
	} catch (error) {
		console.warn('Could not sync the own characters:', error);
	}
}

export async function refreshCharacters(): Promise<void> {
	await reloadCharacters();
	await sync();
}

export function initCharacters(): Promise<void> {
	if (!browser) return Promise.resolve();
	// Asks for the list right away, before slower requests are waiting.
	initPromise ??= Promise.all([initAuth(), reloadCharacters()]).then(sync);
	return initPromise;
}

/** Creates or edits a character. `localOnly` keeps one that isn't published
 *  yet that way. */
export async function createOrEditCharacter(
	character: CharacterDraft,
	{ localOnly = false }: { localOnly?: boolean } = {}
): Promise<Character> {
	return show(await runAlongside<OwnCharacter>('characters.save', { character, localOnly }));
}

/** Publishes a local character, or sends a published one to all relays again. */
export async function publishMyCharacter(id: CharacterId): Promise<Character> {
	return show(await runAlongside<OwnCharacter>('characters.publish', id));
}

export async function setCharacterKeepPublished(id: CharacterId, keep: boolean): Promise<void> {
	show(await runAlongside<OwnCharacter>('characters.keepPublished', { id, keep }));
	if (keep) await sync();
}

/** Removes a local character. A published one gets marked as deleted on the
 *  network, and stays here for {@link restoreMyCharacter} unless
 *  `removeLocal`. */
export async function deleteMyCharacter(
	id: CharacterId,
	{ removeLocal = false }: { removeLocal?: boolean } = {}
): Promise<void> {
	const left = await runAlongside<OwnCharacter | null>('characters.delete', { id, removeLocal });
	if (left) {
		show(left);
		return;
	}
	const { [id]: _removed, ...rest } = own;
	own = rest;
}

/** Undoes the deletion of a published character, keeping its comments. */
export async function restoreMyCharacter(id: CharacterId): Promise<Character> {
	return show(await runAlongside<OwnCharacter>('characters.restore', id));
}

/** Copies a character into a new local one of the user. */
export async function forkCharacter(source: Character): Promise<Character> {
	return show(await runAlongside<OwnCharacter>('characters.fork', source));
}

/** Serializes a character for the "Export" action, which
 *  parseCharacterFile reads. */
export function exportCharacter(character: Character): string {
	return JSON.stringify(character, null, 2);
}

/** Builds a TavernAI/SillyTavern-compatible character-card PNG for `character`
 *  — a small, self-contained image third-party sites/apps already know how
 *  to read (see import/characterCard.ts). Uses the character's first image
 *  as the card's picture when it's reachable, falling back to a blank square
 *  otherwise; either way the result is re-encoded through <canvas> so the
 *  embedded `tEXt` chunk is always written into real, well-formed PNG bytes
 *  regardless of the source image's original format. The card spec has no
 *  required dimensions, so the source image's own aspect ratio is kept as-is
 *  — stretching it to a fixed square would visibly distort anything that
 *  isn't already 1:1. */
export async function exportCharacterAsPng(character: Character): Promise<Blob> {
	const sourceUrl = firstImageUrl(character.media);
	const image = sourceUrl ? await loadImage(sourceUrl).catch(() => null) : null;

	const canvas = document.createElement('canvas');
	const ctx = canvas.getContext('2d');
	if (!ctx) throw new Error('Canvas 2D context unavailable.');

	if (image) {
		canvas.width = image.naturalWidth;
		canvas.height = image.naturalHeight;
		ctx.drawImage(image, 0, 0);
	} else {
		canvas.width = 512;
		canvas.height = 512;
		ctx.fillStyle = '#1f2937';
		ctx.fillRect(0, 0, canvas.width, canvas.height);
	}

	const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'));
	if (!blob) throw new Error('Failed to encode PNG.');
	const bytes = new Uint8Array(await blob.arrayBuffer());
	const withCard = await embedTavernCardInPng(bytes, character);
	return new Blob([withCard], { type: 'image/png' });
}

function loadImage(url: string): Promise<HTMLImageElement> {
	return new Promise((resolve, reject) => {
		const img = new Image();
		img.crossOrigin = 'anonymous';
		img.onload = () => resolve(img);
		img.onerror = () => reject(new Error(`Failed to load image: ${url}`));
		img.src = url;
	});
}
