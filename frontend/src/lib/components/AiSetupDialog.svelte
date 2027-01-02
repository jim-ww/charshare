<script lang="ts">
	import { pushState } from '$app/navigation';
	import {
		canGoBack,
		chooseModel,
		closeAiSetup,
		connectToOllama,
		connectToOpenRouter,
		formatSize,
		getEngine,
		getInstalledModels,
		getModelChoices,
		getSetupJob,
		getSetupProblem,
		getSetupStep,
		getSuggestedModel,
		goBack,
		goTo,
		installEngine,
		isSlow,
		setUpLocally,
		shortName,
		stopSetupJob
	} from '$lib/state/aiSetup.svelte';
	import { getPreferences } from '$lib/state/preferences.svelte';
	import { isSettingsOpen, openSettings } from '$lib/state/settingsModal.svelte';
	import { externalLink, isWailsDesktop } from '$lib/wails';
	import { m } from '$lib/paraglide/messages.js';
	import { onMount, untrack } from 'svelte';
	import AiSetupProgress from './AiSetupProgress.svelte';

	let dialogEl: HTMLDialogElement | undefined;
	let contentEl: HTMLElement | undefined = $state();

	const step = $derived(getSetupStep());
	const job = $derived(getSetupJob());
	const problem = $derived(getSetupProblem());
	const engine = $derived(getEngine());
	const busy = $derived(job !== null);
	const downloading = $derived(job !== null && job.kind !== 'other');

	let address = $state(getPreferences().providerConfigs.ollama.baseUrl);
	let key = $state(getPreferences().providerConfigs.openrouter.apiKey);
	let agreed = $state(getPreferences().providerConfigs.openrouter.tosAgreed);
	let model = $state('');

	const choices = $derived(getModelChoices());
	const chosen = $derived(choices.find(({ name }) => name === model));

	$effect(() => {
		if (step === 'model') untrack(() => (model = getSuggestedModel()));
	});

	// Or else the focus is lost together with the button that was pressed.
	$effect(() => {
		void step;
		void downloading;
		contentEl?.focus();
	});

	// The Back button of the browser or phone closes it, see ConfirmDialog.
	let ownsHistoryEntry = false;
	onMount(() => {
		dialogEl?.showModal();
		pushState('', { aiSetup: true, settingsModal: isSettingsOpen() });
		ownsHistoryEntry = true;
		const handlePopstate = () => {
			if (!ownsHistoryEntry) return;
			ownsHistoryEntry = false;
			closeAiSetup();
		};
		window.addEventListener('popstate', handlePopstate);
		return () => {
			window.removeEventListener('popstate', handlePopstate);
			if (ownsHistoryEntry) history.back();
		};
	});

	function openAiSettings() {
		if (!isSettingsOpen()) {
			// Once the history is back at the page.
			window.addEventListener('popstate', () => setTimeout(() => openSettings('ai')), { once: true });
		}
		closeAiSetup();
	}
</script>

{#snippet choice(title: string, hint: string, badge: string, onclick: () => void)}
	<button
		class="rounded-box border-base-content/20 hover:border-primary hover:bg-base-200 flex w-full cursor-pointer flex-col gap-1 border-2 p-4 text-left disabled:opacity-50"
		type="button"
		disabled={busy}
		{onclick}
	>
		<span class="flex flex-wrap items-center gap-2 font-semibold">
			{title}
			{#if badge}<span class="badge badge-primary badge-sm">{badge}</span>{/if}
		</span>
		<span class="text-sm opacity-70">{hint}</span>
	</button>
{/snippet}

{#snippet link(href: string, text: string)}
	<a class="link self-start text-sm" {href} target="_blank" rel="noreferrer" use:externalLink>{text}</a>
{/snippet}

<dialog bind:this={dialogEl} class="modal modal-bottom sm:modal-middle" onclose={closeAiSetup} aria-labelledby="ai-setup-title">
	<div class="modal-box flex max-h-[92dvh] max-w-lg flex-col gap-4 overflow-y-auto">
		<h3 id="ai-setup-title" class="text-lg font-semibold">{step === 'done' ? m.ai_setup_done() : m.ai_setup_title()}</h3>
		<div class="flex flex-col gap-3 outline-none" tabindex="-1" bind:this={contentEl}>
			{#if downloading}
				<AiSetupProgress />
				<p class="text-sm opacity-70">{isWailsDesktop() ? m.ai_setup_background() : m.ai_setup_background_web()}</p>
			{:else if step === 'where'}
				<p>{m.ai_setup_where()}</p>
				{@render choice(m.ai_setup_local(), m.ai_setup_local_hint(), m.ai_setup_recommended(), () => goTo('have'))}
				{@render choice(m.ai_setup_online(), m.ai_setup_online_hint(), '', () => goTo('online'))}
			{:else if step === 'have'}
				<div>
					<p>{m.ai_setup_have()}</p>
					<p class="text-sm opacity-70">{m.ai_setup_have_hint()}</p>
				</div>
				{@render choice(
					m.ai_setup_have_no(),
					isWailsDesktop() ? m.ai_setup_have_no_hint() : m.ai_setup_have_no_web(),
					'',
					setUpLocally
				)}
				{@render choice(m.ai_setup_have_yes(), m.ai_setup_have_yes_hint(), '', () => goTo('address'))}
			{:else if step === 'address'}
				<form
					class="flex flex-col gap-3"
					onsubmit={(event) => {
						event.preventDefault();
						void connectToOllama(address);
					}}
				>
					<label class="flex flex-col gap-1">
						<span class="text-sm">{m.ai_setup_address()}</span>
						<input class="input input-bordered w-full" bind:value={address} disabled={busy} autocapitalize="off" spellcheck="false" />
						<span class="text-sm opacity-70">{m.ai_tab_ollama_hint()}</span>
					</label>
					<button class="btn btn-primary self-start" disabled={busy || !address.trim()}>
						{busy ? m.ai_setup_connecting() : m.ai_setup_connect()}
					</button>
				</form>
			{:else if step === 'install'}
				{#if engine?.state === 'missing'}
					<p>{m.ai_setup_install()}</p>
					<button class="btn btn-primary self-start" type="button" disabled={busy} onclick={installEngine}>
						{m.ai_setup_download({ size: formatSize(engine.size) })}
					</button>
				{:else}
					<p>{m.ai_setup_unsupported()}</p>
					{@render link('https://ollama.com/download', 'ollama.com/download')}
					<button class="btn btn-primary self-start" type="button" disabled={busy} onclick={setUpLocally}>
						{m.ai_setup_check_again()}
					</button>
				{/if}
			{:else if step === 'model'}
				<div>
					<p>{getInstalledModels().length > 0 ? m.ai_setup_model_choose() : m.ai_setup_model()}</p>
					<p class="text-sm opacity-70">{m.ai_setup_model_hint()}</p>
				</div>
				{#if isSlow()}
					<p class="alert alert-warning text-sm">{m.ai_setup_slow()}</p>
				{/if}
				<div class="flex flex-col gap-2">
					{#each choices as { name, size, best } (name)}
						<label
							class="rounded-box border-base-content/20 has-checked:border-primary flex cursor-pointer items-center gap-3 border-2 p-3"
						>
							<input
								class="radio radio-primary radio-sm"
								type="radio"
								name="ai-setup-model"
								value={name}
								bind:group={model}
								disabled={busy}
							/>
							<span class="min-w-0">
								<span class="block font-semibold break-words">
									{best === null ? shortName(name) : best ? m.ai_setup_model_best() : m.ai_setup_model_small()}
								</span>
								<span class="block text-sm break-words opacity-70">
									{[...(best === null ? [] : [shortName(name)]), size === null ? m.ai_setup_model_installed() : formatSize(size)].join(' · ')}
								</span>
							</span>
						</label>
					{/each}
				</div>
				{#if chosen}
					<button
						class="btn btn-primary self-start"
						type="button"
						disabled={busy}
						onclick={() => chooseModel(chosen.name, chosen.size !== null)}
					>
						{chosen.size === null ? m.ai_setup_model_use() : m.ai_setup_download({ size: formatSize(chosen.size) })}
					</button>
				{/if}
			{:else if step === 'online'}
				<p class="text-sm">{m.ai_setup_openrouter()}</p>
				{@render link('https://openrouter.ai/keys', m.ai_setup_openrouter_open())}
				<form
					class="flex flex-col gap-3"
					onsubmit={(event) => {
						event.preventDefault();
						void connectToOpenRouter(key);
					}}
				>
					<label class="flex flex-col gap-1">
						<span class="text-sm">{m.ai_setup_key()}</span>
						<input class="input input-bordered w-full" type="password" autocomplete="off" bind:value={key} disabled={busy} />
						<span class="text-sm opacity-70">{m.ai_tab_stored_locally()}</span>
					</label>
					<label class="flex cursor-pointer items-start gap-2 text-sm">
						<input class="checkbox checkbox-sm" type="checkbox" bind:checked={agreed} disabled={busy} />
						<span>{m.ai_setup_terms()}</span>
					</label>
					{@render link('https://openrouter.ai/terms', m.ai_setup_terms_open())}
					<div class="flex flex-wrap gap-2">
						<button class="btn btn-primary" disabled={busy || !key.trim() || !agreed}>
							{busy ? m.ai_setup_connecting() : m.ai_setup_connect()}
						</button>
						<button class="btn btn-ghost" type="button" disabled={busy} onclick={openAiSettings}>{m.ai_setup_other()}</button>
					</div>
				</form>
			{:else}
				<p>{m.ai_setup_done_hint()}</p>
			{/if}
			{#if busy && !downloading}
				<span class="loading loading-dots loading-sm" role="status" aria-label={m.ai_setup_connecting()}></span>
			{/if}
			{#if problem}
				<div class="text-sm" role="alert">
					<p class="text-error break-words">{problem.message}</p>
					{#if problem.details}
						<details class="opacity-70">
							<summary class="cursor-pointer">{m.ai_error_details()}</summary>
							<p class="max-h-24 overflow-y-auto break-words whitespace-pre-wrap">{problem.details}</p>
						</details>
					{/if}
				</div>
			{/if}
		</div>
		<div class="modal-action mt-0 justify-between">
			{#if downloading}
				<button class="btn btn-sm btn-ghost" type="button" onclick={stopSetupJob}>{m.ai_setup_stop()}</button>
				<button class="btn btn-sm" type="button" onclick={closeAiSetup}>{m.user_profile_close()}</button>
			{:else if step === 'done'}
				<span></span>
				<button class="btn btn-sm btn-primary" type="button" onclick={closeAiSetup}>{m.ai_setup_finish()}</button>
			{:else}
				{#if canGoBack()}
					<button class="btn btn-sm btn-ghost" type="button" disabled={busy} onclick={goBack}>{m.ai_setup_back()}</button>
				{:else}
					<span></span>
				{/if}
				<button class="btn btn-sm" type="button" onclick={closeAiSetup}>{m.ai_setup_later()}</button>
			{/if}
		</div>
	</div>
	<form method="dialog" class="modal-backdrop">
		<button aria-label={m.confirm_dialog_cancel()}>{m.confirm_dialog_close_label()}</button>
	</form>
</dialog>
