<script lang="ts">
	import { untrack } from 'svelte';
	import { getPreferences, unblockAuthor, updatePreferences } from '$lib/state/preferences.svelte';
	import { getProfile } from '$lib/profiles';
	import type { PubKey } from '$lib/types';
	import { m } from '$lib/paraglide/messages.js';
	import TagCollapse from '$lib/components/TagCollapse.svelte';

	const preferences = $derived(getPreferences());
	const blockedTags = $derived(new Set(preferences.blockedTags));
	let names = $state<Record<PubKey, string>>({});

	$effect(() => {
		for (const author of preferences.blockedAuthors) {
			if (untrack(() => author in names)) continue;
			names[author] = '';
			getProfile(author).then((profile) => (names[author] = profile?.username ?? ''), () => {});
		}
	});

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
	<p class="text-sm opacity-70">
		{m.content_tab_blocked_authors_hint()}
	</p>
</div>
