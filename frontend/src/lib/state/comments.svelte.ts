import type { CharacterId, Comment, CommentId } from '$lib/types';
import { runAlongside } from '$lib/storage';

/** Comments on characters. The Go core gets them from relays (see
 *  core/social/comments.go). */
let comments = $state<Record<CharacterId, Comment[]>>({});
let loading = $state<Record<CharacterId, boolean>>({});
let errors = $state<Record<CharacterId, string | undefined>>({});

let myComments = $state<Comment[]>([]);
let myCommentsLoading = $state(false);

export const getMyComments = (): Comment[] => myComments;
export const isLoadingMyComments = (): boolean => myCommentsLoading;

export async function loadMyComments(): Promise<void> {
	myCommentsLoading = true;
	try {
		myComments = await runAlongside('comments.own', null);
	} finally {
		myCommentsLoading = false;
	}
}

export const getCommentsFor = (characterId: CharacterId): Comment[] => comments[characterId] ?? [];
export const isLoadingComments = (characterId: CharacterId): boolean => loading[characterId] ?? false;

/** Why the comments couldn't be loaded, if so. */
export const getCommentsError = (characterId: CharacterId): string | undefined => errors[characterId];

const latestLoad: Record<CharacterId, number> = {};

export async function loadComments(characterId: CharacterId): Promise<void> {
	const load = (latestLoad[characterId] = (latestLoad[characterId] ?? 0) + 1);
	loading = { ...loading, [characterId]: true };
	try {
		const found = await runAlongside<Comment[]>('comments.list', characterId);
		// An earlier load may lack a comment that was just posted.
		if (load !== latestLoad[characterId]) return;
		comments = { ...comments, [characterId]: found };
		errors = { ...errors, [characterId]: undefined };
	} catch (error) {
		if (load !== latestLoad[characterId]) return;
		errors = { ...errors, [characterId]: error instanceof Error ? error.message : String(error) };
	} finally {
		if (load === latestLoad[characterId]) loading = { ...loading, [characterId]: false };
	}
}

/** `replyTo` is the exact comment being replied to. Threads are shown with a
 *  single level, so the core puts all replies under the first comment. */
export async function addComment(characterId: CharacterId, content: string, replyTo: CommentId | null = null): Promise<void> {
	await runAlongside('comments.post', { characterId, content, replyTo });
	await loadComments(characterId);
}

/** Asks relays to delete a comment. They may not do so, which is why it's
 *  still shown, marked as `deleted`, while any of them has it. */
export async function removeComment(characterId: CharacterId, commentId: CommentId): Promise<void> {
	await runAlongside('comments.delete', commentId);
	await loadComments(characterId);
}

export async function removeMyComment(commentId: CommentId): Promise<void> {
	await runAlongside('comments.delete', commentId);
	myComments = myComments.map((comment) => (comment.id === commentId ? { ...comment, deleted: true } : comment));
}
