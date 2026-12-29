import { goto } from '$app/navigation';

/** Does something once a dialog that is about to close has done so. Open
 *  dialogs have a history entry, and going back from it would undo an earlier
 *  goto or close another dialog. */
export function afterDialog(then: () => void): void {
	window.addEventListener('popstate', () => setTimeout(then), { once: true });
}

/** Goes to a page from a dialog that is about to close. */
export function gotoAfterDialog(url: string | URL): void {
	afterDialog(() => void goto(url));
}
