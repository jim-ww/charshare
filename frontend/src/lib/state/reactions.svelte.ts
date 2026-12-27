import type { CharacterId } from '$lib/types';
import { runAlongside } from '$lib/storage';

/** Likes of characters (see core/social/likes.go). */
interface Likes {
	liked: boolean;
	/** null if no relay can count them. */
	count: number | null;
}

let likes = $state<Record<CharacterId, Likes>>({});

export const isLiked = (id: CharacterId): boolean => likes[id]?.liked ?? false;
export const getLikeCount = (id: CharacterId): number | null => likes[id]?.count ?? null;

export async function loadLikes(id: CharacterId): Promise<void> {
	likes = { ...likes, [id]: await runAlongside<Likes>('likes.get', { id }) };
}

export async function toggleLike(id: CharacterId): Promise<void> {
	likes = { ...likes, [id]: await runAlongside<Likes>('likes.toggle', { id }) };
}
