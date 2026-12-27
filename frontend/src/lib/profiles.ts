import type { PubKey, User } from '$lib/types';
import { runAlongside } from '$lib/storage';

/** Someone's published profile, or null if there is none. */
export const getProfile = (pubkey: PubKey): Promise<User | null> => runAlongside('profile.get', pubkey);
