import type { Character, CharacterId } from '$lib/types';
import { runAlongside, watch } from '$lib/storage';
import { getMyCharacters, isCharacterInMyCharacters, showPublished } from './characters.svelte';
import { getSavedCharacter, showSaved } from './savedCharacters.svelte';

/** Characters of others that chats refer to. */
let cache = $state<Record<CharacterId, Character>>({});
/** Those that couldn't be loaded in time, so that the UI can offer another
 *  character instead of waiting forever. */
let failed = $state<Record<CharacterId, boolean>>({});
const LOAD_TIMEOUT_MS = 8000;
const timeoutMs: Record<CharacterId, number> = {};
const loading = new Map<CharacterId, () => void>();

/** What relays have, or null. */
export const getCharacter = (id: CharacterId): Promise<Character | null> => runAlongside('characters.get', id);

/** Reports the published version, or null if no relay has it, and later ones
 *  until the returned function is called. */
export function followCharacter(id: CharacterId, onUpdate: (character: Character | null) => void): () => void {
	const controller = new AbortController();
	const { signal } = controller;
	const onEvent = ({ character }: { character: Character | null }) => {
		if (signal.aborted) return;
		if (character) {
			showPublished(character);
			showSaved(character);
		}
		onUpdate(character);
	};
	watch('characters.follow', id, { signal, onEvent }).catch((error) => {
		if (!signal.aborted) console.warn('Could not follow a character:', error);
	});
	return () => controller.abort();
}

export function resolveCharacter(id: CharacterId): Character | undefined {
	return getMyCharacters().find((c) => c.id === id) ?? cache[id] ?? getSavedCharacter(id);
}

export function isCharacterLoadFailed(id: CharacterId): boolean {
	return failed[id] === true;
}

function load(id: CharacterId): void {
	loading.get(id)?.();
	const stop = followCharacter(id, (character) => {
		if (character) cache = { ...cache, [id]: character };
		failed = { ...failed, [id]: !resolveCharacter(id) };
	});
	loading.set(id, stop);
	setTimeout(() => {
		stop();
		if (loading.get(id) === stop && !resolveCharacter(id)) failed = { ...failed, [id]: true };
	}, timeoutMs[id]);
}

/** Loads a character once. A saved copy is shown meanwhile, and updated. */
export function ensureCharacterLoaded(id: CharacterId): void {
	if (isCharacterInMyCharacters(id) || cache[id] || loading.has(id)) return;
	timeoutMs[id] = LOAD_TIMEOUT_MS;
	load(id);
}

/** Tries again for twice as long. */
export function retryCharacterLoad(id: CharacterId): void {
	failed = { ...failed, [id]: false };
	timeoutMs[id] = (timeoutMs[id] ?? LOAD_TIMEOUT_MS) * 2;
	load(id);
}
