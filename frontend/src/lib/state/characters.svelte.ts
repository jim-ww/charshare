import { browser } from '$app/environment';
import type { Character, CharacterId } from '$lib/types';
import { firstImageUrl } from '$lib/types/media';
import {
	addPublishedCharacterId,
	loadMyCharacterEntries,
	removeMyCharacterEntry,
	saveLocalOnlyCharacter,
	setKeepPublished as dbSetKeepPublished,
	type LocalCharacterEntry
} from '$lib/db/characters';
import { poolConnected } from '$lib/nostr/pool';
import { confirmDialogWithExtra } from '$lib/state/confirmDialog.svelte';
import type { ImportConflictState } from '$lib/export/importConflict';
import { m } from '$lib/paraglide/messages.js';
import { getKeyring, initAuth } from '$lib/state/auth.svelte';
import {
	createLocalCharacter as nostrCreateLocalCharacter,
	deleteCharacter as nostrDeleteCharacter,
	editLocalCharacter as nostrEditLocalCharacter,
	forkCharacterFromDoc as nostrForkCharacterFromDoc,
	getCharacter,
	publishCharacter as nostrPublishCharacter,
	publishLocalCharacter as nostrPublishLocalCharacter,
	undeleteCharacter as nostrUndeleteCharacter
} from '$lib/nostr/characters';
import { embedTavernCardInPng, parseTavernCardJson, parseTavernCardPng } from '$lib/import/characterCard';

type CharacterFormFields = Parameters<typeof nostrPublishCharacter>[0];

let myCharacters = $state<Character[]>([]);
let publishedMap = $state<Record<CharacterId, boolean>>({});
let keepPublishedMap = $state<Record<CharacterId, boolean>>({});
let ready = $state(false);
let initPromise: Promise<void> | null = null;

/** refresh() has several independent call sites (startup resync, every
 *  publish/delete/fork/import) that can overlap — e.g. a slow startup
 *  `resyncMissing` resync racing a bulk backup restore's own per-item
 *  refreshes. Without this, whichever call happens to *finish* last wins,
 *  even if it started from an older loadMyCharacterEntries() snapshot —
 *  silently reverting characters a later call already got right (see the
 *  "just-imported characters show as published" bug this was written for).
 *  Each call stamps its own start order and only applies its result if
 *  nothing newer has started since. */
let refreshCallSeq = 0;

export function getMyCharacters(): Character[] {
	return myCharacters;
}

/** Whether `id` is in this browser's own local characters index — true even
 *  when its `author` field belongs to a different identity (e.g. a full
 *  backup restored after switching/creating accounts, see restoreCharacter).
 *  Use this instead of an author-pubkey check to decide whether a character
 *  is already accounted for locally, so it isn't also offered as a "save a
 *  copy" candidate via savedCharacters. */
export function isCharacterInMyCharacters(id: CharacterId): boolean {
	return myCharacters.some((c) => c.id === id);
}

/** Whether `id` is a local-only (unpublished) character owned by this
 *  browser. Characters not in the local index at all (someone else's,
 *  found via browse/fork) are treated as published — they only exist
 *  because they were read from the network. */
export function isCharacterLocalOnly(id: CharacterId): boolean {
	return publishedMap[id] === false;
}

/** Whether `id` has opted into "keep published" (see refresh()) — this
 *  browser's own local preference, never published. `false` for anything not
 *  in the local index at all (someone else's character). */
export function isKeepPublished(id: CharacterId): boolean {
	return keepPublishedMap[id] === true;
}

/** Toggles "keep published" for `id`, then refreshes immediately so an
 *  enable takes effect right away instead of waiting for the next unrelated
 *  refresh() call. */
export async function setCharacterKeepPublished(id: CharacterId, keepPublished: boolean): Promise<void> {
	await dbSetKeepPublished(id, keepPublished);
	await refresh();
}

export function isCharactersReady(): boolean {
	return ready;
}

/** Backfills fields added after some local-only characters were already
 *  saved to IndexedDB, so old entries don't crash on the newer field being
 *  undefined. */
function normalizeLocalCharacter(character: Character): Character {
	return {
		...character,
		example_dialogues: character.example_dialogues ?? [],
		media: character.media ?? []
	};
}

type ResolvedEntry = { character: Character; published: boolean; keepPublished?: boolean };

/** The actual network resolve/resync for one entry — unchanged from before
 *  this was split out of refresh() below, just given a name so it can run
 *  per-entry instead of only as part of one giant Promise.all. */
async function resolveEntry(
	entry: LocalCharacterEntry,
	resyncMissing: boolean,
	keyring: ReturnType<typeof getKeyring>
): Promise<ResolvedEntry | null> {
	if (!entry.published) {
		if (!entry.character) return null;
		const character = normalizeLocalCharacter(entry.character);
		// A local-only entry can be wrong — e.g. a character imported from a
		// backup that raced the relay pool's connection during the network check (see
		// restoreCharacter) can get filed as local-only even though it's
		// really already published. Only worth checking on startup resync;
		// a normal local-only draft has no reason to suddenly appear on the
		// network between one refresh() and the next.
		if (resyncMissing && keyring && character.author === keyring.publicKey) {
			const onNetwork = await getCharacter(entry.id);
			if (onNetwork.ok) {
				await addPublishedCharacterId(entry.id, onNetwork.doc);
				return { character: onNetwork.doc, published: true, keepPublished: entry.keepPublished };
			}
		}
		return { character, published: false, keepPublished: entry.keepPublished };
	}
	const result = await getCharacter(entry.id);
	if (result.ok) {
		// Keep the local cache in sync with whatever the relay just returned, so
		// it stays a good fallback for the next time no relay is reachable.
		await addPublishedCharacterId(entry.id, result.doc);
		return { character: result.doc, published: true, keepPublished: entry.keepPublished };
	}
	// Not found on this relay. If we're doing a startup resync — or this
	// entry has opted into "keep published" (see setCharacterKeepPublished),
	// which extends the same healing to every refresh(), not just the
	// once-per-app-start resync — and this is our own cached, already-signed
	// copy, the connected relay simply never got this document (new relay /
	// relay switch / it just hasn't seen it yet) — republish the exact
	// signed snapshot as-is rather than dropping it. Otherwise (no cache, or
	// not our own character) this is just an unreachable relay or someone
	// else's doc — fall back to the cache without writing.
	if (
		(resyncMissing || entry.keepPublished) &&
		entry.character &&
		keyring &&
		entry.character.author === keyring.publicKey
	) {
		try {
			const republished = await nostrPublishLocalCharacter(normalizeLocalCharacter(entry.character));
			await addPublishedCharacterId(entry.id, republished);
			return { character: republished, published: true, keepPublished: entry.keepPublished };
		} catch {
			// Relay write failed (e.g. still not connected) — fall through to
			// the cached-copy fallback below instead of losing the character.
		}
	}
	return entry.character
		? { character: normalizeLocalCharacter(entry.character), published: true, keepPublished: entry.keepPublished }
		: null;
}

/** Applies one resolved entry to the reactive state in place — preserves
 *  list position for an entry that was already shown from cache (see
 *  refresh() below), only appending for one that had no cached copy at all
 *  (an entry that resolveEntry can only return non-null for once the
 *  network confirms it exists). */
function applyResolvedEntry({ character, published, keepPublished }: ResolvedEntry): void {
	const idx = myCharacters.findIndex((c) => c.id === character.id);
	if (idx >= 0) {
		const next = [...myCharacters];
		next[idx] = character;
		myCharacters = next;
	} else {
		myCharacters = [...myCharacters, character];
	}
	publishedMap = { ...publishedMap, [character.id]: published };
	keepPublishedMap = { ...keepPublishedMap, [character.id]: keepPublished === true };
}

/** `resyncMissing` handles connecting to a relay that's never seen this
 *  author's data before — e.g. a fresh relay, or a user who switched relays
 *  in Preferences between sessions (see spec: configurable relays). Only
 *  meaningful on the initial load (see initCharacters) — re-publishing on
 *  every refresh() (e.g. right after a normal edit) would just be redundant
 *  network writes for a relay that's reachable and already current. */
async function refresh(options?: { resyncMissing?: boolean }): Promise<void> {
	const callSeq = ++refreshCallSeq;
	const resyncMissing = options?.resyncMissing ?? false;
	const entries = await loadMyCharacterEntries();
	if (callSeq !== refreshCallSeq) return;

	// Paint whatever's already cached locally immediately, from IndexedDB
	// alone — no network round-trip in the way. The per-entry resolve loop
	// below only refines each one's published/keepPublished status (and
	// heals/republishes it if needed) in place as its own relay round trip
	// completes; it must never gate the first paint, or "My Characters"
	// ends up blocked behind however long a slow/dead relay in the active
	// set takes to answer (or give up) — which is the whole rest of the
	// list, dead relay or not, since Promise.all previously wouldn't write
	// anything until every single entry had finished.
	const cached = entries.filter((entry): entry is LocalCharacterEntry & { character: Character } => entry.character !== undefined);
	myCharacters = cached.map((entry) => normalizeLocalCharacter(entry.character));
	publishedMap = Object.fromEntries(cached.map((entry) => [entry.id, entry.published]));
	keepPublishedMap = Object.fromEntries(cached.map((entry) => [entry.id, entry.keepPublished === true]));
	// isCharactersReady() gates the whole "My Characters"/"All" list behind a
	// loading message (see routes/characters/+page.svelte) — it must flip as
	// soon as the cache paint above lands, not after the network resolve
	// loop below finishes, or the immediate paint this function just did is
	// invisible behind that loading message for however long the network
	// phase takes regardless.
	ready = true;

	const anyKeepPublished = entries.some((e) => e.keepPublished);
	if (resyncMissing || anyKeepPublished) await poolConnected();
	if (callSeq !== refreshCallSeq) return;
	const keyring = getKeyring();

	await Promise.all(
		entries.map(async (entry) => {
			const result = await resolveEntry(entry, resyncMissing, keyring);
			// A newer refresh() call has started since — applying this one's
			// result now would clobber that newer call's (possibly already
			// applied) data with something stale. Same guard as before, just
			// checked per-entry now instead of once for the whole batch.
			if (callSeq !== refreshCallSeq || !result) return;
			applyResolvedEntry(result);
		})
	);
}

/** Re-runs the same load/resync logic initCharacters() gates behind its
 *  once-per-page initPromise — for callers that want a fresh resync without
 *  waiting for a full page reload (e.g. pull-to-refresh). */
export function refreshCharacters(): Promise<void> {
	return refresh({ resyncMissing: true });
}

/** Test-only escape hatch: same as refreshCharacters(), but exposes the
 *  `resyncMissing` toggle so tests can exercise the non-resync path too. */
export function __refreshCharactersForTests(options?: { resyncMissing?: boolean }): Promise<void> {
	return refresh(options);
}

export function initCharacters(): Promise<void> {
	if (!browser) return Promise.resolve();
	if (!initPromise) {
		initPromise = (async () => {
			// initAuth() is called alongside initCharacters() in +layout.svelte,
			// not awaited before it — wait here so getKeyring() inside refresh()
			// is actually populated for the author-ownership check.
			await initAuth();
			// refresh() itself flips `ready` as soon as the local-cache paint
			// lands, well before this promise resolves — see its own comment.
			await refresh({ resyncMissing: true });
		})();
	}
	return initPromise;
}

/** Creates or edits a character. `localOnly` controls whether a *new*
 *  character (or a still-unpublished one) is published to the network or kept
 *  purely in this browser's local storage. Editing a character that's
 *  already published always stays published — publish is one-way except
 *  via the explicit "keep local" choice at creation time. */
export async function createOrEditCharacter(
	fields: CharacterFormFields,
	options?: { localOnly?: boolean }
): Promise<Character> {
	const localOnly = options?.localOnly ?? false;

	if (!fields.id) {
		if (localOnly) {
			const doc = await nostrCreateLocalCharacter(fields);
			await saveLocalOnlyCharacter(doc);
			await refresh();
			return doc;
		}
		const doc = await nostrPublishCharacter(fields);
		await addPublishedCharacterId(doc.id, doc);
		await dbSetKeepPublished(doc.id, true);
		await refresh();
		return doc;
	}

	if (isCharacterLocalOnly(fields.id)) {
		// myCharacters is a $state array, so its elements are reactive proxies —
		// de-proxy before this escapes into relay-publish/IndexedDB writes, both of which
		// use structured cloning under the hood and throw on a live Proxy (see
		// publishMyCharacter/restoreMyCharacter below for the same fix).
		const existing = myCharacters.find((c) => c.id === fields.id);
		if (!existing) throw new Error('Character not found.');
		const edited = await nostrEditLocalCharacter($state.snapshot(existing), fields);
		if (localOnly) {
			await saveLocalOnlyCharacter(edited);
			await refresh();
			return edited;
		}
		const published = await nostrPublishLocalCharacter(edited);
		await addPublishedCharacterId(published.id, published);
		await dbSetKeepPublished(published.id, true);
		await refresh();
		return published;
	}

	const doc = await nostrPublishCharacter(fields);
	await addPublishedCharacterId(doc.id, doc);
	await refresh();
	return doc;
}

export async function publishMyCharacter(id: CharacterId): Promise<Character> {
	// De-proxy: myCharacters is a $state array, and publishLocalCharacter/addPublishedCharacterId
	// both eventually hit a structured-clone boundary (nostr-tools' event signing, idb-keyval's
	// IndexedDB set) that throws "Proxy object could not be cloned" on a live
	// Svelte reactive proxy — e.g. publishing a freshly-forked character.
	const existing = myCharacters.find((c) => c.id === id);
	if (!existing) throw new Error('Character not found.');
	const doc = await nostrPublishLocalCharacter($state.snapshot(existing));
	await addPublishedCharacterId(doc.id, doc);
	// Publishing is the moment this character starts actually mattering on the
	// network — opt it into "keep published" by default so it self-heals on
	// every refresh() if a relay switch or flaky relay ever drops it, instead
	// of silently going missing until the user notices and hits "Republish".
	await dbSetKeepPublished(doc.id, true);
	await refresh();
	return doc;
}

/** Deletes a character. A local-only (never-published) character just drops
 *  out of the local index — there's nothing on the network to touch.
 *
 *  A published character always gets tombstoned on the network (peers who already
 *  synced it can't be forced to erase their copy either way — see
 *  nostr/characters.ts:deleteCharacter). `removeLocal` controls whether the
 *  local "My Characters" entry is dropped too:
 *  - false (remote-only): the entry stays (now pointing at the tombstoned
 *    doc, see restoreMyCharacter) — a one-click Restore later reuses the
 *    same id and un-deletes it, preserving its comment history instead of
 *    starting over under a new id.
 *  - true (both): the entry is removed as well, same as deleting a
 *    local-only character — nothing left to restore from on this device. */
export async function deleteMyCharacter(id: CharacterId, options?: { removeLocal?: boolean }): Promise<void> {
	if (isCharacterLocalOnly(id)) {
		await removeMyCharacterEntry(id);
	} else {
		await nostrDeleteCharacter(id);
		if (options?.removeLocal) await removeMyCharacterEntry(id);
	}
	await refresh();
}

/** Reverses a "delete remote only" — a fresh signed version of the locally-
 *  cached (tombstoned) copy with `deleted: false`, under the same id/version
 *  chain (see nostr/characters.ts:undeleteCharacter), so the id and every
 *  comment already posted on it come back untouched. */
export async function restoreMyCharacter(id: CharacterId): Promise<Character> {
	// See publishMyCharacter above — de-proxy before this hits a
	// structured-clone boundary.
	const existing = myCharacters.find((c) => c.id === id);
	if (!existing) throw new Error('Character not found.');
	const doc = await nostrUndeleteCharacter($state.snapshot(existing));
	await addPublishedCharacterId(doc.id, doc);
	await refresh();
	return doc;
}

/** Forks `source` into a new local-only character owned by the current user
 *  (see nostr/characters.ts:forkCharacterFromDoc) — kept unpublished until
 *  the user edits and explicitly publishes it. Takes the already-resolved
 *  character directly rather than re-fetching by id, so forking a saved
 *  character whose author is currently unreachable on the network still
 *  works — the caller (the character detail page) already has a verified
 *  copy on screen, from wherever it originally resolved it. */
export async function forkCharacter(source: Character): Promise<Character> {
	const doc = nostrForkCharacterFromDoc(source);
	await saveLocalOnlyCharacter(doc);
	await refresh();
	return doc;
}

/** Restores a character from a full data backup, preserving its original id
 *  (unlike importCharacterDraft, which is for importing someone else's shared
 *  character and deliberately mints a new id). Used by dataExport.ts's bulk
 *  "characters" category import, so re-restoring the same backup merges
 *  instead of piling up duplicate copies every time.
 *
 *  - Already published under this id → the network is authoritative, skipped.
 *  - Not tracked locally, but published on the network → just linked into the
 *    local index, network content wins.
 *  - Not tracked locally at all → added as a new local-only character.
 *  - Tracked locally as a local-only draft → the higher `version` wins; on a
 *    tie with differing content, the user is asked which to keep. */
export async function restoreCharacter(
	character: Character,
	options: { conflict?: ImportConflictState } = {}
): Promise<'added' | 'updated' | 'skipped'> {
	const entries = await loadMyCharacterEntries();
	const existingEntry = entries.find((e) => e.id === character.id);

	if (existingEntry?.published) return 'skipped';

	const existing = existingEntry?.character;
	if (!existing) {
		// A fresh import runs before the relay pool has necessarily connected — without
		// waiting here, this network check can race the connection and lose,
		// wrongly filing an already-published character as local-only (see
		// refresh()'s resyncMissing, which waits for the same reason).
		await poolConnected();
		const onNetwork = await getCharacter(character.id);
		if (onNetwork.ok) {
			await addPublishedCharacterId(character.id, onNetwork.doc);
			await refresh();
			return 'added';
		}
		await saveLocalOnlyCharacter(character);
		await refresh();
		return 'added';
	}

	if (character.version < existing.version) return 'skipped';
	if (character.version === existing.version && JSON.stringify(character) === JSON.stringify(existing)) {
		return 'skipped';
	}
	if (character.version === existing.version && !options.conflict?.replaceAll) {
		const result = await confirmDialogWithExtra({
			title: m.import_conflict_title(),
			message: m.characters_restore_conflict_message({ name: existing.name }),
			confirmLabel: m.import_conflict_replace(),
			extraLabel: m.import_conflict_replace_all()
		});
		if (result === 'cancel') return 'skipped';
		if (result === 'extra' && options.conflict) options.conflict.replaceAll = true;
	}

	await saveLocalOnlyCharacter(character);
	await refresh();
	return 'updated';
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
export async function importCharacterCardJson(json: string): Promise<CharacterFormFields> {
	return { ...(await parseTavernCardJson(json)), media: [] };
}

/** Same as importCharacterCardJson, but for a card embedded in a PNG image
 *  (the common TavernAI/SillyTavern distribution format — see
 *  import/characterCard.ts). */
export async function importCharacterCardPng(bytes: Uint8Array): Promise<CharacterFormFields> {
	return { ...(await parseTavernCardPng(bytes)), media: [] };
}

/** Parses a previously-exported character JSON into a fresh draft — strips
 *  id/version/timestamps/forked_from so importing always creates a brand new
 *  character rather than colliding with the source. */
export function importCharacterDraft(json: string): CharacterFormFields {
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
