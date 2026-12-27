import type { PubKey } from './user';

/** Anything published to a relay and authenticated by a signature carries these.
 *  Compose with `& Signed` rather than duplicating these fields per type. */
export interface Signed {
  author: PubKey;
  created_at: number;
  updated_at: number;
}

/** Documents that support soft-delete via a new signed snapshot,
 *  rather than being removed from the graph. */
export interface Tombstonable {
  deleted: boolean;
  deleted_at: number | null;
}
