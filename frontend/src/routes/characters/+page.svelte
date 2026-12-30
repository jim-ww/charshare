<script lang="ts">
	import { onMount } from "svelte";
	import { page } from "$app/state";
	import { goto } from "$app/navigation";
	import { resolve } from "$app/paths";
	import type { Character } from "$lib/types";
	import {
		getMyCharacters,
		isCharacterLocalOnly,
		isCharactersReady,
		refreshCharacters,
	} from "$lib/state/characters.svelte";
	import { getSavedCharacters } from "$lib/state/savedCharacters.svelte";
	import { getCurrentUser } from "$lib/state/auth.svelte";
	import { openSettings } from "$lib/state/settingsModal.svelte";
	import { findAuthor } from "$lib/profiles";
	import CharacterCard from "$lib/components/CharacterCard.svelte";
	import PullToRefresh from "$lib/components/PullToRefresh.svelte";
	import TagCarousel from "$lib/components/TagCarousel.svelte";
	import {
		getPreferences,
		isAuthorBlocked,
		isCharacterBlocked,
		isCharacterHidden,
		isOfflineMode,
		updatePreferences,
	} from "$lib/state/preferences.svelte";
	import {
		isAuthorFollowed,
		loadFollowedAuthors,
	} from "$lib/state/contacts.svelte";
	import {
		effectiveQuery,
		getNetworkError,
		getNetworkResults,
		getNetworkSortOrder,
		getRemoteResults,
		getSearchQuery,
		getSearchedQuery,
		getSelectedTags,
		isNetworkExhausted,
		isNetworkLoading,
		isNetworkLoadingMore,
		isSearching,
		loadMoreNetwork,
		nextTag,
		queryMatcher,
		refreshNetwork,
		runSearch,
		setNetworkSortOrder,
		setSearchQuery,
		setSelectedTags,
		sortByPublishedAt,
		wantedQuery,
	} from "$lib/state/search.svelte";
	import { renderInSteps } from "$lib/renderInSteps.svelte";
	import { m } from "$lib/paraglide/messages.js";

	type ListFilter = "all" | "mine" | "saved" | "published" | "network";
	type BrowseScope = "global" | "subscribed";
	let listFilter = $state<ListFilter>("all");
	let browseScope = $state<BrowseScope>("global");
	let showHidden = $state(false);
	let hideForks = $state(false);
	const showNsfw = $derived(getPreferences().showNsfw);
	const networkResults = $derived(getNetworkResults());
	// Tracks the last "?q="/"?tags=" we actually ran a search for, so
	// navigating here with a new query (e.g. from the NavBar on another page)
	// re-triggers the search exactly once instead of looping against the
	// shared search state.
	let lastRunQuery: string | null = $state(null);
	let lastRunTags: string | null = $state(null);

	// Not filtered by `!c.deleted` — a "delete remote only" deliberately keeps
	// the local entry around (see characters.svelte.ts:deleteMyCharacter) so
	// it can still be found and republished under the same id later. Filtering
	// it out here would make that option indistinguishable from "delete both"
	// (see savedCharacters below, which has the same reasoning for the
	// already-tombstoned characters other people saved).
	const myCharacters = $derived(getMyCharacters());
	const savedCharacters = $derived(getSavedCharacters());
	const savedIds = $derived(new Set(savedCharacters.map((c) => c.id)));
	const ready = $derived(isCharactersReady());

	onMount(() => {
		refreshNetwork();
		loadFollowedAuthors();
	});

	function handlePullRefresh() {
		return Promise.all([
			refreshCharacters(),
			refreshNetwork(),
			loadFollowedAuthors(),
			runSearch(),
		]);
	}

	$effect(() => {
		const q = page.url.searchParams.get("q") ?? "";
		const tagsParam = page.url.searchParams.get("tags") ?? "";
		if (q !== lastRunQuery || tagsParam !== lastRunTags) {
			lastRunQuery = q;
			lastRunTags = tagsParam;
			setSearchQuery(q);
			setSelectedTags(
				new Set(tagsParam.split(",").filter(Boolean)),
			);
			runSearch();
		}
	});

	/** Changes the chosen tags and reflects the new selection into the URL (so it's
	 *  shareable/bookmarkable the same way the free-text query already is),
	 *  then re-runs the search immediately — unlike free text, a checkbox
	 *  toggle is itself the "submit" action. */
	function handleTags(changed: Set<string>) {
		setSelectedTags(changed);
		const params = new URLSearchParams(page.url.searchParams);
		const tags = [...getSelectedTags()];
		if (tags.length > 0) params.set("tags", tags.join(","));
		else params.delete("tags");
		lastRunTags = params.get("tags") ?? "";
		goto(`${resolve("/characters")}?${params}`, {
			replaceState: true,
			keepFocus: true,
			noScroll: true,
		});
		runSearch();
	}

	// What a search would look for, if it isn't what was searched last.
	const unsearchedQuery = $derived.by(() => {
		const query = getSearchQuery().trim();
		return query && wantedQuery() !== getSearchedQuery() ? query : "";
	});
	// The public key of the author whose characters were searched.
	let searchedAuthor = $state<string | null>(null);
	$effect(() => {
		const query = getSearchedQuery();
		searchedAuthor = null;
		if (!query.startsWith("@") || !blocksAnything) return;
		findAuthor(query).then(
			(author) => {
				if (query === getSearchedQuery()) searchedAuthor = author;
			},
			() => {},
		);
	});
	const blockedAuthorSearched = $derived(searchedAuthor !== null && isAuthorBlocked(searchedAuthor));
	const blocksAnything = $derived(
		getPreferences().blockedAuthors.length > 0 || getPreferences().blockedTags.length > 0,
	);

	const results = $derived.by(() => {
		const remoteResults = getRemoteResults();
		const searchedQuery = getSearchedQuery();
		const rawQuery = getSearchQuery().trim();
		const isAuthorQuery = rawQuery.startsWith("@");
		const isForkQuery = rawQuery.startsWith("fork:");
		// Selected tags don't apply to an "@" author lookup or a "fork:" link —
		// see runSearch.
		const trimmed = isAuthorQuery || isForkQuery ? rawQuery : effectiveQuery();
		const matches = queryMatcher(trimmed);
		const me = getCurrentUser();

		const combined = new Map<string, Character>();

		// "@name"/"@pubkey" author search and "fork:<id>" both have no
		// meaningful local text-match equivalent — remoteResults (browseByAuthor/
		// browseForksOf) is the whole answer for either.
		if (!isAuthorQuery && !isForkQuery) {
			const localMatches = [
				...myCharacters,
				...savedCharacters,
			].filter(matches);
			for (const c of localMatches) combined.set(c.id, c);
			for (const c of networkResults) {
				if (matches(c)) {
					if (!combined.has(c.id))
						combined.set(c.id, c);
				}
			}
		}
		if (searchedQuery) {
			for (const c of remoteResults) {
				if (!combined.has(c.id)) combined.set(c.id, c);
			}
		}

		let list = [...combined.values()];
		if (!isAuthorQuery && !isForkQuery) {
			list = sortByPublishedAt(list, getNetworkSortOrder());
		}
		if (listFilter === "mine")
			list = list.filter((c) => c.author === me);
		else if (listFilter === "saved")
			list = list.filter((c) => savedIds.has(c.id));
		else if (listFilter === "published") {
			list = list.filter(
				(c) => c.author === me && !isCharacterLocalOnly(c.id),
			);
		} else if (listFilter === "network") {
			list = list.filter(
				(c) => c.author !== me && !savedIds.has(c.id),
			);
		}
		if (!showHidden) {
			list = list.filter((c) => !isCharacterHidden(c.id) && !isCharacterBlocked(c, me));
		}
		if (!showNsfw) {
			list = list.filter((c) => !c.nsfw);
		}
		if (hideForks) {
			list = list.filter((c) => c.forked_from === null);
		}
		if (browseScope === "subscribed") {
			list = list.filter((c) => isAuthorFollowed(c.author));
		}
		return list;
	});
	const rendered = renderInSteps(() => results.length, 36, 12);
</script>

<PullToRefresh onrefresh={handlePullRefresh}>
<div class="p-4">
	<div class="mb-6 flex flex-col items-center gap-3">
		<TagCarousel
			selected={getSelectedTags()}
			ontoggle={(tag) => handleTags(nextTag(getSelectedTags(), tag))}
			onadd={(tags) => handleTags(new Set([...getSelectedTags(), ...tags]))}
			canLeaveOut
		/>
		<div
			class="flex flex-wrap items-center justify-center gap-x-5 gap-y-1"
		>
			<label
				class="label cursor-pointer gap-2 py-0"
				title={m.char_list_scope_global_tooltip()}
			>
				<input
					type="radio"
					name="browseScope"
					class="radio radio-sm"
					value="global"
					bind:group={browseScope}
				/>
				<span class="label-text"
					>{m.char_list_scope_global()}</span
				>
			</label>
			<label
				class="label cursor-pointer gap-2 py-0"
				title={m.char_list_scope_subscribed_tooltip()}
			>
				<input
					type="radio"
					name="browseScope"
					class="radio radio-sm"
					value="subscribed"
					bind:group={browseScope}
				/>
				<span class="label-text"
					>{m.char_list_scope_subscribed()}</span
				>
			</label>
			<div class="divider divider-horizontal mx-0 my-0 h-4 self-center"></div>
			<label
				class="label cursor-pointer gap-2 py-0"
				title={m.char_list_filter_all_tooltip()}
			>
				<input
					type="radio"
					name="listFilter"
					class="radio radio-sm"
					value="all"
					bind:group={listFilter}
				/>
				<span class="label-text"
					>{m.char_list_filter_all()}</span
				>
			</label>
			<label
				class="label cursor-pointer gap-2 py-0"
				title={m.char_list_mine_only_tooltip()}
			>
				<input
					type="radio"
					name="listFilter"
					class="radio radio-sm"
					value="mine"
					bind:group={listFilter}
				/>
				<span class="label-text"
					>{m.char_list_mine_only()}</span
				>
			</label>
			<label
				class="label cursor-pointer gap-2 py-0"
				title={m.char_list_filter_published_tooltip()}
			>
				<input
					type="radio"
					name="listFilter"
					class="radio radio-sm"
					value="published"
					bind:group={listFilter}
				/>
				<span class="label-text"
					>{m.char_list_filter_published()}</span
				>
			</label>
			<label
				class="label cursor-pointer gap-2 py-0"
				title={m.char_list_saved_only_tooltip()}
			>
				<input
					type="radio"
					name="listFilter"
					class="radio radio-sm"
					value="saved"
					bind:group={listFilter}
				/>
				<span class="label-text"
					>{m.char_list_saved_only()}</span
				>
			</label>
			<label
				class="label cursor-pointer gap-2 py-0"
				title={m.char_list_filter_network_tooltip()}
			>
				<input
					type="radio"
					name="listFilter"
					class="radio radio-sm"
					value="network"
					bind:group={listFilter}
				/>
				<span class="label-text"
					>{m.char_list_filter_network()}</span
				>
			</label>

			<label class="label cursor-pointer gap-2 py-0">
				<input
					type="checkbox"
					class="toggle toggle-sm"
					bind:checked={showHidden}
				/>
				<span class="label-text"
					>{m.char_list_show_hidden()}</span
				>
			</label>
			<label class="label cursor-pointer gap-2 py-0">
				<input
					type="checkbox"
					class="toggle toggle-sm toggle-warning"
					checked={showNsfw}
					onchange={(e) =>
						updatePreferences({
							showNsfw: e
								.currentTarget
								.checked,
						})}
				/>
				<span class="label-text"
					>{m.char_list_show_nsfw()}</span
				>
			</label>
			<label class="label cursor-pointer gap-2 py-0">
				<input
					type="checkbox"
					class="toggle toggle-sm"
					bind:checked={hideForks}
				/>
				<span class="label-text"
					>{m.char_list_hide_forks()}</span
				>
			</label>
			{#if !getSearchedQuery()}
				<label class="label cursor-pointer gap-2 py-0">
					<span class="label-text"
						>{m.char_list_sort_label()}</span
					>
					<select
						class="select select-bordered select-xs"
						value={getNetworkSortOrder()}
						onchange={(e) =>
							setNetworkSortOrder(
								e.currentTarget.value === "asc"
									? "asc"
									: "desc",
							)}
					>
						<option value="desc"
							>{m.char_list_sort_newest()}</option
						>
						<option value="asc"
							>{m.char_list_sort_oldest()}</option
						>
					</select>
				</label>
			{/if}
		</div>
	</div>

	{#if !ready}
		<p>{m.char_list_loading()}</p>
	{:else if results.length === 0 && (listFilter === "all" || listFilter === "network") && !getSearchedQuery() && isNetworkLoading()}
		<!-- The network feed's first page (or a retry — see search.svelte.ts)
		     is still in flight: an empty result so far doesn't yet mean the
		     network truly has nothing, so don't claim "no characters found"
		     ahead of that actually being known. -->
		<p>{m.char_list_loading()}</p>
	{:else if results.length === 0 && isSearching()}
		<p>{m.char_list_loading()}</p>
	{:else if results.length === 0}
		<p class="opacity-70">
			{#if (listFilter === "all" || listFilter === "network") && isOfflineMode()}
				{m.char_list_offline()}
			{:else if listFilter !== "mine" && getNetworkError()}
				{m.error_generic({ message: getNetworkError() ?? "" })}
			{:else if listFilter === "mine" && !getSearchQuery().trim()}
				{m.char_list_empty_mine()}
			{:else if unsearchedQuery}
				{m.char_list_search_hint({ query: unsearchedQuery })}
			{:else if blockedAuthorSearched}
				{m.char_list_empty_blocked_author()}
			{:else}
				{m.char_list_empty_all()}
				{#if blocksAnything}{m.char_list_empty_blocked()}{/if}
			{/if}
		</p>
		{#if blocksAnything && listFilter !== "mine" && !unsearchedQuery}
			<button class="btn btn-sm mt-2" type="button" onclick={() => openSettings("content")}>
				{m.char_list_open_blocked()}
			</button>
		{/if}
	{:else}
		<div
			class="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-6"
		>
			{#each results.slice(0, rendered.count) as character (character.id)}
				<CharacterCard {character} />
			{/each}
		</div>
		{#if !getSearchedQuery() && !isNetworkExhausted()}
			<div class="mt-4 flex justify-center">
				<button
					class="btn btn-sm"
					type="button"
					disabled={isNetworkLoadingMore()}
					onclick={loadMoreNetwork}
				>
					{isNetworkLoadingMore()
						? m.char_list_loading()
						: m.char_list_load_more()}
				</button>
			</div>
		{/if}
	{/if}
</div>
</PullToRefresh>
