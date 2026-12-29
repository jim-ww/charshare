import { m } from '$lib/paraglide/messages.js';
import type { PubKey } from '$lib/types';
import { notify } from './notifications.svelte';
import { blockAuthor, unblockAuthor } from './preferences.svelte';

/** Blocks someone and offers to undo it, as their characters disappear along
 *  with the button that did it. */
export async function blockWithUndo(pubkey: PubKey): Promise<void> {
	await blockAuthor(pubkey);
	notify(m.author_blocked_notice(), {
		action: { label: m.author_blocked_undo(), onClick: () => void unblockAuthor(pubkey) }
	});
}
