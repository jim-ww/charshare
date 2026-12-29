<script lang="ts">
	import { untrack } from 'svelte';
	import { blockAuthor, getPreferences, unblockAuthor, updatePreferences } from '$lib/state/preferences.svelte';
	import { findAuthor, getUsernames } from '$lib/profiles';
	import type { PubKey } from '$lib/types';
	import { m } from '$lib/paraglide/messages.js';
	import TagCollapse from '$lib/components/TagCollapse.svelte';

	const preferences = $derived(getPreferences());
	const blockedTags = $derived(new Set(preferences.blockedTags));
	let names = $state<Record<PubKey, string>>({});

	$effect(() => {
		const unnamed = preferences.blockedAuthors.filter((author) => untrack(() => !(author in names)));
		if (unnamed.length === 0) return;
		for (const author of unnamed) names[author] = '';
		getUsernames(unnamed).then((found) => Object.assign(names, found), () => {});
	});

	let typedAuthor = $state('');
	let blocking = $state(false);
	let blockError = $state('');

	async function handleBlock(event: SubmitEvent) {
		event.preventDefault();
		const typed = typedAuthor.trim().replace(/^@/, '');
		if (!typed || blocking) return;
		blocking = true;
		blockError = '';
		try {
			const author = await findAuthor(typed);
			if (author) {
				await blockAuthor(author);
				typedAuthor = '';
			} else {
				blockError = m.content_tab_block_author_unknown({ name: typed });
			}
		} catch (error) {
			blockError = m.error_generic({ message: error instanceof Error ? error.message : String(error) });
		} finally {
			blocking = false;
		}
	}

	function handleToggleTag(tag: string) {
		const tags = blockedTags.has(tag)
			? preferences.blockedTags.filter((t) => t !== tag)
			: [...preferences.blockedTags, tag];
		updatePreferences({ blockedTags: tags });
	}
</script>

<div class="flex flex-col gap-2">
	<TagCollapse selected={blockedTags} ontoggle={handleToggleTag} label={m.content_tab_blocked_tags_label()} />
	<p class="text-sm opacity-70">{m.content_tab_blocked_tags_hint()}</p>

	<span class="label-text mt-2">{m.content_tab_blocked_authors_label()}</span>
	<ul class="flex flex-col gap-1">
		{#each preferences.blockedAuthors as author (author)}
			<li class="flex items-center justify-between gap-2 rounded-box bg-base-200 px-3 py-1">
				<span class="min-w-0 truncate" title={author}>
					{names[author] ? `@${names[author]}` : `${author.slice(0, 8)}…`}
				</span>
				<button class="btn btn-sm btn-ghost" type="button" onclick={() => unblockAuthor(author)}>
					{m.user_profile_unblock()}
				</button>
			</li>
		{:else}
			<li class="text-sm opacity-60">{m.content_tab_no_blocked_authors()}</li>
		{/each}
	</ul>
	<form class="flex gap-2" onsubmit={handleBlock}>
		<input
			class="input input-bordered input-sm min-w-0 grow"
			bind:value={typedAuthor}
			oninput={() => (blockError = '')}
			aria-label={m.content_tab_block_author_placeholder()}
			placeholder={m.content_tab_block_author_placeholder()}
		/>
		<button class="btn btn-sm" type="submit" disabled={blocking || !typedAuthor.trim()}>{m.user_profile_block()}</button>
	</form>
	{#if blockError}
		<p class="text-error text-sm">{blockError}</p>
	{/if}
	<p class="text-sm opacity-70">
		{m.content_tab_blocked_authors_hint()}
	</p>
</div>
