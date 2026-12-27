import type { Character } from "$lib/types";
import { runAlongside, watch } from "$lib/storage";

export type BrowseSortOrder = "desc" | "asc";

/** A page of all published characters (see core/social/browse.go). */
interface Page {
	characters: Character[];
	more: boolean;
}

export function sortByPublishedAt(characters: Character[], order: BrowseSortOrder): Character[] {
	return [...characters].sort((a, b) => (order === "desc" ? b.created_at - a.created_at : a.created_at - b.created_at));
}

let query = $state("");
// Tags picked via the tag checkboxes — kept separate from the free-text
// `query` so selecting a tag never clutters the visible search box; they're
// folded back in (see effectiveQuery) wherever matching/searching happens.
let selectedTags = $state<Set<string>>(new Set());
let remoteResults = $state<Character[]>([]);
let networkResults = $state<Character[]>([]);
let networkExhausted = $state(false);
let networkLoadingMore = $state(false);
// Tells "nothing found" from "not known yet".
let networkLoading = $state(false);
let networkError = $state<string | null>(null);
let networkSortOrder = $state<BrowseSortOrder>("desc");
let searching = $state(false);
let searchedQuery = $state("");

export function getNetworkSortOrder(): BrowseSortOrder {
	return networkSortOrder;
}

/** Changes sort order and restarts the network feed from scratch — an
 *  in-progress cursor was walked in the old order, so it can't be resumed
 *  under the new one. */
export function setNetworkSortOrder(order: BrowseSortOrder): void {
	if (order === networkSortOrder) return;
	networkSortOrder = order;
	void refreshNetwork();
}

export function getSearchQuery(): string {
	return query;
}

export function setSearchQuery(value: string): void {
	query = value;
}

export function getSelectedTags(): Set<string> {
	return selectedTags;
}

export function toggleTag(tag: string): void {
	const next = new Set(selectedTags);
	if (next.has(tag)) next.delete(tag);
	else next.add(tag);
	selectedTags = next;
}

/** Replaces the whole selected-tags set — used to restore it from the `tags`
 *  URL param (see routes/characters/+page.svelte). */
export function setSelectedTags(tags: Set<string>): void {
	selectedTags = tags;
}

/** The query actually used for matching/search, folding the selected tags in
 *  ahead of any free-text words — same shape `matchesQuery`/`browseByTag`
 *  already expect, just assembled without ever touching the visible input. */
export function effectiveQuery(): string {
	return [...selectedTags, ...queryWords(query)].join(" ");
}

export function getRemoteResults(): Character[] {
	return remoteResults;
}

export function getNetworkResults(): Character[] {
	return networkResults;
}

export function isNetworkExhausted(): boolean {
	return networkExhausted;
}

export function isNetworkLoadingMore(): boolean {
	return networkLoadingMore;
}

export function isNetworkLoading(): boolean {
	return networkLoading;
}

/** Why the network couldn't be browsed, if so. */
export function getNetworkError(): string | null {
	return networkError;
}

let refresh = new AbortController();

/** Starts the network feed over, showing characters as they arrive. */
export async function refreshNetwork(): Promise<void> {
	refresh.abort();
	const { signal } = (refresh = new AbortController());
	networkLoading = true;
	networkError = null;
	const arrived = new Map<string, Character>();
	const onEvent = (character: Character) => {
		if (signal.aborted) return;
		arrived.set(character.id, character);
		networkResults = sortByPublishedAt([...arrived.values()], networkSortOrder);
	};
	try {
		const page = await watch<Page, Character>("browse.start", { oldestFirst: networkSortOrder === "asc" }, { signal, onEvent });
		if (signal.aborted) return;
		networkResults = page.characters;
		networkExhausted = !page.more;
	} catch (error) {
		if (!signal.aborted) networkError = error instanceof Error ? error.message : String(error);
	} finally {
		if (!signal.aborted) networkLoading = false;
	}
}

export async function loadMoreNetwork(): Promise<void> {
	if (networkExhausted || networkLoadingMore || networkLoading) return;
	networkLoadingMore = true;
	const { signal } = refresh;
	try {
		const page = await runAlongside<Page>("browse.more", null);
		if (signal.aborted) return;
		networkResults = [...networkResults, ...page.characters];
		networkExhausted = !page.more;
	} catch (error) {
		console.warn("Could not load more characters:", error);
	} finally {
		networkLoadingMore = false;
	}
}

export function isSearching(): boolean {
	return searching;
}

export function getSearchedQuery(): string {
	return searchedQuery;
}

/** Splits a search query into its individual word tokens. */
export function queryWords(q: string): string[] {
	return q.trim().toLowerCase().split(/\s+/).filter(Boolean);
}

/** A character matches a query word if it carries that word as an exact tag,
 *  or if the word appears as part of its name — never plain substring-of-tag,
 *  so "fem" doesn't accidentally match a "female" tag the way it can a name. */
function matchesWord(c: Character, word: string): boolean {
	return (
		c.tags.some((t) => t.toLowerCase() === word) ||
		c.name.toLowerCase().includes(word)
	);
}

/** A character matches a query only if it satisfies every word — tag words
 *  narrow to characters carrying ALL of them (AND, not OR), and any word that
 *  isn't one of the character's tags must instead appear in its name. */
export function matchesQuery(c: Character, q: string): boolean {
	const words = queryWords(q);
	return words.every((w) => matchesWord(c, w));
}

/** Searches the network for characters with all words and tags. "@" with a
 *  username or public key finds an author's characters instead, and "fork:"
 *  with an ID finds forks. */
export function searchNetwork(query: string, tags: string[] = []): Promise<Character[]> {
	return runAlongside("browse.search", { query, tags });
}

let latestSearch = 0;

export async function runSearch(): Promise<void> {
	const search = ++latestSearch;
	const rawQuery = query.trim();
	const alone = rawQuery.startsWith("@") || rawQuery.startsWith("fork:");
	const wanted = alone ? rawQuery : effectiveQuery();
	searching = true;
	networkError = null;
	try {
		if (!wanted) {
			remoteResults = [];
			searchedQuery = "";
			await refreshNetwork();
			return;
		}
		const found = await searchNetwork(rawQuery, alone ? [] : [...selectedTags]);
		if (search !== latestSearch) return;
		remoteResults = found;
		searchedQuery = wanted;
	} catch (error) {
		if (search !== latestSearch) return;
		remoteResults = [];
		searchedQuery = wanted;
		networkError = error instanceof Error ? error.message : String(error);
	} finally {
		if (search === latestSearch) searching = false;
	}
}
