import { browser } from '$app/environment';
import type { Character, CharacterId } from '$lib/types';
import { run } from '$lib/storage';

/** Copies of other people's characters, which stay usable if the author
 *  deletes them or no relay has them. The Go core owns them (see
 *  core/data/characters.go); this is a copy for the UI to show. */
interface SavedCharacter {
	character: Character;
	/** Saved for a chat, not by the user. */
	auto: boolean;
}

let entries = $state<Record<CharacterId, SavedCharacter>>({});
let ready = $state(false);
let initPromise: Promise<void> | null = null;

export async function reloadSavedCharacters(): Promise<void> {
	const list = await run<SavedCharacter[]>('saved.list');
	entries = Object.fromEntries(list.map((entry) => [entry.character.id, entry]));
	ready = true;
}

export function initSavedCharacters(): Promise<void> {
	if (!browser) return Promise.resolve();
	initPromise ??= reloadSavedCharacters();
	return initPromise;
}

export const isSavedCharactersReady = (): boolean => ready;
export const getSavedCharacters = (): Character[] => Object.values(entries).map(({ character }) => character);
export const getSavedCharacter = (id: CharacterId): Character | undefined => entries[id]?.character;
export const isCharacterSaved = (id: CharacterId): boolean => id in entries;
export const isCharacterAutoSaved = (id: CharacterId): boolean => entries[id]?.auto === true;

/** Saves a copy. `auto` is for characters the user only chats with, and doesn't
 *  change ones they saved themselves. */
export async function saveCharacterLocally(character: Character, { auto = false }: { auto?: boolean } = {}): Promise<void> {
	const entry = await run<SavedCharacter>('saved.save', { character, auto });
	entries = { ...entries, [character.id]: entry };
}

/** Shows a version that was just received, which the core has saved. */
export function showSaved(character: Character): void {
	const entry = entries[character.id];
	if (entry && character.updated_at > entry.character.updated_at) {
		entries = { ...entries, [character.id]: { ...entry, character } };
	}
}

/** Restores saved characters from a backup, replacing existing ones. */
export async function restoreSavedCharacters(characters: Character[]): Promise<('added' | 'updated')[]> {
	const results: ('added' | 'updated')[] = [];
	try {
		for (const character of characters) results.push(await run('saved.import', character));
	} finally {
		await reloadSavedCharacters();
	}
	return results;
}

export async function unsaveCharacter(id: CharacterId): Promise<void> {
	await run('saved.remove', id);
	const { [id]: _removed, ...rest } = entries;
	entries = rest;
}
