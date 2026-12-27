import defaults from '$lib/core/gen/defaults.json';

/** Used until the user configures others, and to find anyone's relay list. */
export const DEFAULT_NOSTR_RELAYS: string[] = defaults.preferences.nostrRelays;
