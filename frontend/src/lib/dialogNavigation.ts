import { goto } from '$app/navigation';

/** Goes to a page from a dialog that is about to close. Open dialogs have a
 *  history entry, and going back from it would cancel an earlier goto. */
export function gotoAfterDialog(url: string | URL): void {
	window.addEventListener('popstate', () => setTimeout(() => void goto(url)), { once: true });
}
