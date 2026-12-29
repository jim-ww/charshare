import type { CharacterId } from './character';
import type { Signed, Tombstonable } from './signed';

export type CommentId = string; // uuid

export const MAX_COMMENT_LENGTH = 2000;

export interface CommentFields {
  id: CommentId;
  character_id: CharacterId;
  content: string; // required, non-empty
  parent_id: CommentId | null; // null = top-level comment, otherwise the comment being replied to
}

export type Comment = CommentFields &
  Signed &
  Tombstonable & {
    /** Whether the user has blocked the author. */
    blocked: boolean;
  };
