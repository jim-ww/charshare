import { callCore } from '$lib/core';
import type { Keyring, User } from '$lib/types';

export interface AccountBackup {
	keyring: Keyring;
	profileFields?: { username: string; description: string; image_url?: string };
}

/** Builds a backup file holding the key as a standard `nsec`, plus the profile
 *  so a restore doesn't depend on a relay still serving it. */
export function exportAccountBackup(keyring: Keyring, profile?: User | null): Promise<string> {
	return callCore('identity.exportBackup', { keyring, profile });
}

/** Reads a backup file or a bare `nsec1...`. Rejects if it's neither. */
export function parseAccountBackup(input: string): Promise<AccountBackup> {
	return callCore('identity.parseBackup', input);
}
