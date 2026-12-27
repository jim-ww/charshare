import { browser } from '$app/environment';
import type { Character, CharacterDraft, CharacterId } from '$lib/types';
import { firstImageUrl } from '$lib/types/media';
import { run, runAlongside, watch } from '$lib/storage';
import { confirmDialogWithExtra } from '$lib/state/confirmDialog.svelte';
import { initAuth } from '$lib/state/auth.svelte';
import { reloadSavedCharacters } from '$lib/state/savedCharacters.svelte';
import type { ImportConflictState } from '$lib/export/importConflict';
import { embedTavernCardInPng, parseTavernCardJson, parseTavernCardPng } from '$lib/import/characterCard';
import { m } from '$lib/paraglide/messages.js';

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

let own = $state<Record<CharacterId, OwnCharacter>>({});
let ready = $state(false);
let initPromise: Promise<void> | null = null;

const shown = $derived(
	Object.values(own)
		.map(({ character }) => character)
		.filter((character) => character !== null)
);

export const getMyCharacters = (): Character[] => shown;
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

async function reload(): Promise<void> {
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
	await reload();
	await sync();
}

export function initCharacters(): Promise<void> {
	if (!browser) return Promise.resolve();
	initPromise ??= initAuth().then(refreshCharacters);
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

/** Restores characters from a backup with their IDs, so doing it again makes
 *  no duplicates. Those by other authors become saved characters, as the user
 *  couldn't change them. */
export async function restoreCharacters(
	characters: (Character & { keep_published?: boolean })[],
	conflict?: ImportConflictState
): Promise<('added' | 'updated' | 'skipped')[]> {
	const results: ('added' | 'updated' | 'skipped')[] = [];
	const restore = (character: Character & { keep_published?: boolean }, replace: boolean) =>
		runAlongside<'added' | 'updated' | 'skipped' | 'conflict'>('characters.import', {
			character,
			keepPublished: character.keep_published === true,
			replace
		});
	try {
		for (const character of characters) {
			let result = await restore(character, conflict?.replaceAll ?? false);
			if (result === 'conflict') {
				const answer = await confirmDialogWithExtra({
					title: m.import_conflict_title(),
					message: m.characters_restore_conflict_message({ name: character.name }),
					confirmLabel: m.import_conflict_replace(),
					extraLabel: m.import_conflict_replace_all()
				});
				if (answer === 'extra' && conflict) conflict.replaceAll = true;
				result = answer === 'cancel' ? 'skipped' : await restore(character, true);
			}
			results.push(result === 'conflict' ? 'skipped' : result);
		}
	} finally {
		await Promise.all([reload(), reloadSavedCharacters()]);
	}
	return results;
}

/** Serializes a character for the "Export" action — plain JSON so it round-trips
 *  through importCharacterDraft (see below). */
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

/** Parses a raw TavernAI/SillyTavern character-card JSON blob (the "V1" flat
 *  shape, or the wrapped "V2" `chara_card_v2` spec) into a fresh draft — same
 *  "always creates a new character" contract as importCharacterDraft, since
 *  a third-party card has no id in our system to collide with. No embedded
 *  image support here (see the PNG variant below) — images stay externally
 *  hosted only, per the "no upload" rule the character form enforces. */
export async function importCharacterCardJson(json: string): Promise<CharacterDraft> {
	return { ...(await parseTavernCardJson(json)), media: [] };
}

/** Same as importCharacterCardJson, but for a card embedded in a PNG image
 *  (the common TavernAI/SillyTavern distribution format — see
 *  import/characterCard.ts). */
export async function importCharacterCardPng(bytes: Uint8Array): Promise<CharacterDraft> {
	return { ...(await parseTavernCardPng(bytes)), media: [] };
}

/** Parses a previously-exported character JSON into a fresh draft — strips
 *  id/version/timestamps/forked_from so importing always creates a brand new
 *  character rather than colliding with the source. */
export function importCharacterDraft(json: string): CharacterDraft {
	let parsed: unknown;
	try {
		parsed = JSON.parse(json);
	} catch {
		throw new Error('Not valid JSON.');
	}
	if (typeof parsed !== 'object' || parsed === null || typeof (parsed as Character).name !== 'string') {
		throw new Error('Not a valid character export.');
	}
	const source = parsed as Character;
	return {
		name: source.name,
		media: Array.isArray(source.media) ? source.media : [],
		description: source.description ?? '',
		personality: source.personality ?? '',
		scenario: source.scenario ?? '',
		tags: source.tags ?? [],
		nsfw: source.nsfw ?? false,
		language: source.language ?? '',
		system_prompt: source.system_prompt ?? '',
		first_message: source.first_message ?? '',
		alternate_greetings: source.alternate_greetings ?? [],
		example_dialogues: source.example_dialogues ?? [],
		comments_enabled: source.comments_enabled ?? true,
		slideshow_enabled: source.slideshow_enabled ?? false
	};
}
