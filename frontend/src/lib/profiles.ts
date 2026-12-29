import type { PubKey, User } from '$lib/types';
import { runAlongside } from '$lib/storage';

/** Someone's published profile, or null if there is none. */
export const getProfile = (pubkey: PubKey): Promise<User | null> => runAlongside('profile.get', pubkey);

/** Someone's public key, by @name or public key, or null if nobody is found. */
export async function findAuthor(author: string): Promise<PubKey | null> {
	return (await runAlongside<string>('profile.find', author.trim().replace(/^@/, ''))) || null;
}

/** The names of several people, without those that aren't known. */
export const getUsernames = (pubkeys: PubKey[]): Promise<Record<PubKey, string>> => runAlongside('profile.names', pubkeys);
