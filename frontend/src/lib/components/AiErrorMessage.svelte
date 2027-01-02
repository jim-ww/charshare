<script lang="ts">
	import type { AiProblem } from '$lib/ai/errors';
	import { openAiSetup } from '$lib/state/aiSetup.svelte';
	import { getPreferences } from '$lib/state/preferences.svelte';
	import { openSettings } from '$lib/state/settingsModal.svelte';
	import { m } from '$lib/paraglide/messages.js';

	interface Props {
		problem: AiProblem;
	}

	let { problem }: Props = $props();
</script>

<div class="flex flex-col items-start gap-1 text-sm" role="alert">
	<p class="text-error break-words">{problem.message}</p>
	{#if problem.settings}
		<div class="flex flex-wrap gap-2">
			{#if !getPreferences().aiConfigured}
				<button class="btn btn-sm btn-primary" type="button" onclick={openAiSetup}>{m.ai_setup_button()}</button>
			{/if}
			<button class="btn btn-sm" type="button" onclick={() => openSettings('ai')}>
				{m.ai_error_open_settings()}
			</button>
		</div>
	{/if}
	{#if problem.details}
		<details class="max-w-full text-xs opacity-70">
			<summary class="cursor-pointer">{m.ai_error_details()}</summary>
			<p class="max-h-24 overflow-y-auto break-words whitespace-pre-wrap">{problem.details}</p>
		</details>
	{/if}
</div>
