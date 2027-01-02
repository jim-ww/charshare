import { resolve } from '$app/paths';
import { callCore } from '$lib/core';
import { clearMediaBackup } from '$lib/db/mediaBackup';
import { cookieName, localStorageKey } from '$lib/paraglide/runtime';
import { erase } from '$lib/storage';
import { eraseRest, isWailsDesktop, reloadWindow } from '$lib/wails';

/** Deletes all of the user's data. Fails if the account, chats and so on
 *  couldn't be deleted. Returns errors about the rest. Continue with
 *  {@link startOver}. */
export async function eraseEverything(): Promise<string[]> {
	await erase();
	const rest = await Promise.allSettled([
		clearMediaBackup(),
		callCore('ai.eraseEngine', null),
		'caches' in globalThis && caches.delete('transformers-cache'), // voices and speech recognition
		isWailsDesktop() && eraseRest()
	]);
	// Other sites can have the same origin, like on GitHub Pages.
	for (const key of Object.keys(localStorage)) {
		if (key.startsWith('charshare:') || key === localStorageKey) localStorage.removeItem(key);
	}
	document.cookie = `${cookieName}=; path=/; max-age=0`;
	return rest.flatMap((result) => (result.status === 'rejected' ? [String(result.reason?.message ?? result.reason)] : []));
}

/** Opens the app again, like for the first time. */
export async function startOver(): Promise<void> {
	if (!isWailsDesktop()) return location.replace(resolve('/'));
	history.replaceState(null, '', resolve('/'));
	await reloadWindow();
}
