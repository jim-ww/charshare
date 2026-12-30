import { browser } from "$app/environment";
import defaults from "$lib/core/gen/defaults.json";
import { run, save } from "$lib/storage";
import type { Character, Preferences, ProviderConfig } from "$lib/types";

/** Shown until the saved preferences are loaded. */
export const DEFAULT_PREFERENCES = defaults.preferences as unknown as Preferences;

/** The Go core owns preferences (see core/data/preferences.go); this is a copy
 *  for the UI to show. */
let preferences = $state.raw<Preferences>(DEFAULT_PREFERENCES);
let ready = $state(false);
let initPromise: Promise<void> | null = null;

export function getPreferences(): Preferences {
	return preferences;
}

/** The relay set the app actually talks to right now — the user's own
 *  configured `nostrRelays` (see NetworkTab.svelte). A fresh install starts
 *  from `DEFAULT_NOSTR_RELAYS` (set as the initial preference value), but if
 *  the user deliberately clears the list down to nothing, that's treated as
 *  offline mode (see isOfflineMode) rather than silently falling back to the
 *  defaults — otherwise there would be no way to actually go offline. */
export function getActiveRelays(): string[] {
	return preferences.nostrRelays;
}

/** True once the user has cleared their relay list down to nothing — the
 *  UI should treat this as "offline" rather than "the network legitimately
 *  has zero results." */
export function isOfflineMode(): boolean {
	return getActiveRelays().length === 0;
}

export function isPreferencesReady(): boolean {
	return ready;
}

/** Safe to call multiple times; the underlying load only happens once. */
export function initPreferences(): Promise<void> {
	if (!browser) return Promise.resolve();
	if (!initPromise) {
		initPromise = reloadPreferences().then(() => {
			ready = true;
		});
		initPromise.catch(() => (initPromise = null));
	}
	return initPromise;
}

export async function reloadPreferences(): Promise<void> {
	const id = ++latestChange;
	const loaded = await run<Preferences>("preferences.get");
	if (id === latestChange) preferences = loaded;
}

let latestChange = 0;

/** Shows `optimistic` right away, so that sliders and text fields follow the
 *  user, then what the core made of it unless there's a newer change. */
async function change(
	operation: string,
	input: unknown = null,
	optimistic: Partial<Preferences> = {},
): Promise<void> {
	const id = ++latestChange;
	preferences = { ...preferences, ...optimistic };
	const result = await save<Preferences>(`preferences.${operation}`, input);
	if (id === latestChange) preferences = result;
}

export function updatePreferences(patch: Partial<Preferences>): Promise<void> {
	return change("update", patch, patch);
}

/** Updates the active provider's config, which is also kept for when the user
 *  switches providers and back. */
export function updateProviderConfig(
	patch: Partial<ProviderConfig>,
): Promise<void> {
	const provider = { ...preferences.provider, ...patch } as ProviderConfig;
	const providerConfigs = { ...preferences.providerConfigs, [provider.provider]: provider };
	return change("updateProvider", patch, { provider, providerConfigs });
}

/** Switches the active provider, restoring its last-saved config. */
export async function switchProvider(
	next: ProviderConfig["provider"],
): Promise<void> {
	if (next === preferences.provider.provider) return;
	await change("switchProvider", next, { provider: preferences.providerConfigs[next] });
}

export function isCharacterHidden(characterId: string): boolean {
	return preferences.hiddenCharacterIds.includes(characterId);
}

export async function hideCharacter(characterId: string): Promise<void> {
	if (preferences.hiddenCharacterIds.includes(characterId)) return;
	await updatePreferences({
		hiddenCharacterIds: [...preferences.hiddenCharacterIds, characterId],
	});
}

export async function unhideCharacter(characterId: string): Promise<void> {
	await updatePreferences({
		hiddenCharacterIds: preferences.hiddenCharacterIds.filter(
			(id) => id !== characterId,
		),
	});
}

export function isCommentHidden(commentId: string): boolean {
	return preferences.hiddenCommentIds.includes(commentId);
}

/** Hides a comment locally — this browser only, not a network action. The
 *  comment itself is untouched; anyone else, including its author, still
 *  sees it exactly as published. See landing page: no user gets the power
 *  to take another user's speech away, so a comment can only be hidden
 *  from the person choosing to hide it, never removed for everyone. */
export async function hideComment(commentId: string): Promise<void> {
	if (preferences.hiddenCommentIds.includes(commentId)) return;
	await updatePreferences({
		hiddenCommentIds: [...preferences.hiddenCommentIds, commentId],
	});
}

export async function unhideComment(commentId: string): Promise<void> {
	await updatePreferences({
		hiddenCommentIds: preferences.hiddenCommentIds.filter(
			(id) => id !== commentId,
		),
	});
}

export function isAuthorBlocked(authorPubkey: string): boolean {
	return preferences.blockedAuthors.includes(authorPubkey);
}

/** Whether the user, whose own ones never are, has blocked a character's author
 *  or one of its tags. Like Blocked in core/social/browse.go, but usable while
 *  typing. */
export function isCharacterBlocked(character: Pick<Character, "author" | "tags">, me: string | null): boolean {
	return (
		character.author !== me &&
		(isAuthorBlocked(character.author) || character.tags.some((tag) => preferences.blockedTags.includes(tag)))
	);
}

/** Blocks an author locally — their characters stop showing up for this user
 *  only. Not a network action: the author
 *  isn't notified and can still publish; nothing prevents them from being
 *  unblocked and reappearing later. */
export async function blockAuthor(authorPubkey: string): Promise<void> {
	if (preferences.blockedAuthors.includes(authorPubkey)) return;
	await updatePreferences({
		blockedAuthors: [...preferences.blockedAuthors, authorPubkey],
	});
}

export async function unblockAuthor(authorPubkey: string): Promise<void> {
	await updatePreferences({
		blockedAuthors: preferences.blockedAuthors.filter(
			(pub) => pub !== authorPubkey,
		),
	});
}

/** Resets the fields in the Advanced section of the active provider. */
export function resetAdvancedProviderDefaults(): Promise<void> {
	return change("resetSampling");
}

export function __setPreferencesForTests(patch: Partial<Preferences>): void {
	preferences = { ...preferences, ...patch };
	void run("storage.set", { key: "charshare:preferences", value: preferences });
}
