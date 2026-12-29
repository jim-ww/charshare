import { notify } from '$lib/state/notifications.svelte';
import { m } from '$lib/paraglide/messages.js';

/** Copies a link, or shows it if that isn't possible. */
export async function copyLink(url: string, done: string): Promise<void> {
	try {
		await navigator.clipboard.writeText(url);
		notify(done, { kind: 'success' });
	} catch {
		notify(`${m.chat_sidebar_share_link_failed()} ${url}`, { kind: 'warning', duration: 0 });
	}
}
