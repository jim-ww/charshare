import { m } from '$lib/paraglide/messages.js';
import { dismissNotification, notify } from './notifications.svelte';

let notice: string | null = null;

/** Reminds of backing up a new account until that is done, or the user closes
 *  it. `backUp` returns whether there is a backup now. */
export function showBackupNotice(backUp: () => Promise<boolean>): void {
	dismissBackupNotice();
	notice = notify(m.account_tab_publish_backup_notice(), {
		kind: 'warning',
		duration: 0,
		action: {
			label: m.account_tab_publish_backup_notice_action(),
			// The action closes the notice, also if nothing gets saved.
			onClick: () => void backUp().then((done) => done || showBackupNotice(backUp))
		}
	});
}

export function dismissBackupNotice(): void {
	if (notice) dismissNotification(notice);
	notice = null;
}
