import type { PubKey } from '$lib/types';
import { getCurrentUser } from '$lib/state/auth.svelte';
import { notify } from '$lib/state/notifications.svelte';
import { runAlongside } from '$lib/storage';
import { m } from '$lib/paraglide/messages.js';

/** Who the user follows (see core/social/contacts.go), as shown. */
let followed = $state<Record<PubKey, boolean>>({});
let loadedFor: PubKey | null = null;
let latestChange = 0;

export function isAuthorFollowed(authorPubkey: PubKey): boolean {
	return followed[authorPubkey] ?? false;
}

function show(pubkeys: PubKey[]): void {
	followed = Object.fromEntries(pubkeys.map((pubkey) => [pubkey, true]));
}

/** Loads the list once per account and session. */
export async function loadFollowedAuthors(): Promise<void> {
	const me = getCurrentUser();
	if (!me || loadedFor === me) return;
	loadedFor = me;
	followed = {};
	const change = latestChange;
	try {
		const pubkeys = await runAlongside<PubKey[]>('contacts.list', null);
		if (loadedFor === me && change === latestChange) show(pubkeys);
	} catch (error) {
		if (loadedFor === me) loadedFor = null; // try again next time
		console.warn('Could not load who you follow:', error);
	}
}

async function setFollowed(pubkey: PubKey, follow: boolean): Promise<void> {
	const change = ++latestChange;
	const before = followed;
	followed = { ...followed, [pubkey]: follow };
	try {
		const pubkeys = await runAlongside<PubKey[]>(follow ? 'contacts.follow' : 'contacts.unfollow', pubkey);
		if (change === latestChange) show(pubkeys);
	} catch (error) {
		followed = { ...followed, [pubkey]: before[pubkey] ?? false };
		notify(m.error_generic({ message: error instanceof Error ? error.message : String(error) }), { kind: 'error' });
	}
}

export const followAuthor = (pubkey: PubKey): Promise<void> => setFollowed(pubkey, true);
export const unfollowAuthor = (pubkey: PubKey): Promise<void> => setFollowed(pubkey, false);
