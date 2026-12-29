<script lang="ts">
	import { needsOllamaOrigin, pullCommand } from '$lib/ai/ollama';
	import { notifyError } from '$lib/state/notifications.svelte';
	import { externalLink } from '$lib/wails';
	import { m } from '$lib/paraglide/messages.js';

	interface Props {
		model: string;
	}

	/** How to get an AI for people who don't have one. */
	let { model }: Props = $props();
	const command = $derived(pullCommand(model));
	const origin = needsOllamaOrigin() ? location.origin : null;

	let copied = $state(false);

	function copy(text: string) {
		navigator.clipboard.writeText(text).then(() => {
			copied = true;
			setTimeout(() => (copied = false), 1500);
		}, notifyError);
	}
</script>

<div class="rounded-box bg-base-200 p-3 text-sm">
	<h4 class="font-semibold">{m.ai_tab_setup_heading()}</h4>
	<ol class="mt-1 flex list-decimal flex-col gap-1 pl-5">
		<li>
			{m.ai_tab_setup_install()}
			<a class="link" href="https://ollama.com/download" target="_blank" rel="noreferrer" use:externalLink>{m.ai_tab_setup_site()}</a>
		</li>
		{#if command}
			<li>
				{m.ai_tab_setup_pull()}
				<span class="mt-1 flex flex-wrap items-center gap-2">
					<code class="bg-base-300 rounded px-2 py-1 break-all">{command}</code>
					<button class="btn btn-xs" type="button" onclick={() => copy(command)}>
						{copied ? m.text_copied() : m.ai_copy_command()}
					</button>
				</span>
			</li>
		{:else}
			<li>{m.ai_tab_setup_model()}</li>
		{/if}
		{#if origin}
			<li>
				{m.ai_tab_setup_origin({ origin })}
				<a class="link" href="https://docs.ollama.com/faq" target="_blank" rel="noreferrer" use:externalLink>{m.ai_tab_setup_origin_help()}</a>
			</li>
		{/if}
		<li>{m.ai_tab_setup_test()}</li>
	</ol>
</div>
