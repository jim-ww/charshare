import { m } from '$lib/paraglide/messages.js';
import type { Character, PubKey } from '$lib/types';
import { notify } from './notifications.svelte';
import { blockAuthor, hideCharacter, unblockAuthor, unhideCharacter } from './preferences.svelte';

/** Blocks someone and offers to undo it, as their characters disappear along
 *  with the button that did it. */
export async function blockWithUndo(pubkey: PubKey): Promise<void> {
	await blockAuthor(pubkey);
	notify(m.author_blocked_notice(), {
		action: { label: m.author_blocked_undo(), onClick: () => void unblockAuthor(pubkey) }
	});
}

/** Hides a character from the list, or shows it again, and offers to undo it. */
export async function toggleHiddenWithUndo({ id, name }: Character, hide: boolean): Promise<void> {
	await (hide ? hideCharacter(id) : unhideCharacter(id));
	notify(hide ? m.char_hidden_notice({ name }) : m.char_unhidden_notice({ name }), {
		kind: 'success',
		action: hide ? { label: m.author_blocked_undo(), onClick: () => void unhideCharacter(id) } : undefined
	});
}
