<script lang="ts">
	import {
		getPreferences,
		updateProviderConfig,
		switchProvider,
		resetAdvancedProviderDefaults
	} from '$lib/state/preferences.svelte';
	import type { ProviderConfig } from '$lib/types';
	import { untrack } from 'svelte';
	import { describeAiError, describeFailedCheck, providerLabel, type AiProblem, type FailedCheck } from '$lib/ai/errors';
	import { runAlongside } from '$lib/storage';
	import { checkAiNeeded, eraseEngine, getEngine, isAiNeeded, loadEngine, openAiSetup } from '$lib/state/aiSetup.svelte';
	import { confirmDialog } from '$lib/state/confirmDialog.svelte';
	import { notifyError } from '$lib/state/notifications.svelte';
	import { externalLink, isWailsDesktop } from '$lib/wails';
	import { m } from '$lib/paraglide/messages.js';

	const preferences = $derived(getPreferences());
	const provider = $derived(preferences.provider);
	// No third-party ToS applies to what users run themselves.
	const isOwn = $derived(provider.provider === 'ollama' || provider.provider === 'browser');
	const needsTosAgreement = $derived(!isOwn && !provider.tosAgreed);
	const label = $derived(providerLabel(provider.provider));

	const terms = $derived(
		{
			openrouter: 'https://openrouter.ai/terms',
			huggingface: 'https://huggingface.co/terms-of-service',
			ollama: undefined,
			browser: undefined,
			openai_compatible: undefined
		}[provider.provider]
	);

	interface AdvancedField {
		key: 'temperature' | 'max_tokens' | 'context_size' | 'top_k' | 'top_p' | 'min_p' | 'repetition_penalty' | 'frequency_penalty';
		label: () => string;
		hint: () => string;
		step?: number;
		min?: number;
		max?: number;
		/** The ones that it's sent to (see core/ai/provider.go), if not all. */
		providers?: ProviderConfig['provider'][];
	}

	const advanced: AdvancedField[] = [
		{ key: 'temperature', label: m.ai_tab_temperature_label, hint: m.ai_tab_temperature_hint, step: 0.1 },
		{ key: 'max_tokens', label: m.ai_tab_max_tokens_label, hint: m.ai_tab_max_tokens_hint },
		{ key: 'context_size', label: m.ai_tab_context_size_label, hint: m.ai_tab_context_size_hint },
		{ key: 'top_k', label: m.ai_tab_top_k_label, hint: m.ai_tab_top_k_hint, providers: ['ollama', 'browser'] },
		{ key: 'top_p', label: m.ai_tab_top_p_label, hint: m.ai_tab_top_p_hint, step: 0.1 },
		{ key: 'min_p', label: m.ai_tab_min_p_label, hint: m.ai_tab_min_p_hint, step: 0.01, min: 0, max: 1 },
		{
			key: 'repetition_penalty',
			label: m.ai_tab_repetition_penalty_label,
			hint: m.ai_tab_repetition_penalty_hint,
			step: 0.1,
			providers: ['ollama', 'browser', 'openrouter']
		},
		{
			key: 'frequency_penalty',
			label: m.ai_tab_frequency_penalty_label,
			hint: m.ai_tab_frequency_penalty_hint,
			step: 0.1,
			providers: ['openrouter', 'huggingface', 'openai_compatible']
		}
	];

	let testing = $state<AbortController | null>(null);
	let result = $state<{ problem: AiProblem | null } | null>(null);

	// It's about settings that have changed since.
	$effect(() => {
		void provider;
		return untrack(() => () => {
			testing?.abort();
			testing = null;
			result = null;
		});
	});

	async function handleTest() {
		const controller = new AbortController();
		const tested = provider;
		testing = controller;
		result = null;
		let problem: AiProblem | null = null;
		try {
			const failed = await runAlongside<FailedCheck | null>('ai.check', null, { signal: controller.signal });
			if (failed) problem = describeFailedCheck(failed, tested);
		} catch (error) {
			problem = describeAiError(error, tested);
		}
		if (testing !== controller) return;
		testing = null;
		result = { problem };
		if (!problem) void checkAiNeeded();
	}

	void loadEngine().catch(console.error);
	void checkAiNeeded();

	async function handleEraseEngine() {
		const sure = await confirmDialog({
			title: m.ai_tab_erase_engine(),
			message: m.ai_tab_erase_engine_confirm(),
			confirmLabel: m.ai_tab_erase_engine(),
			danger: true
		});
		if (sure) await eraseEngine().catch(notifyError);
	}

	type KeysOf<T> = T extends unknown ? keyof T : never;
	type AnyProviderKey = KeysOf<ProviderConfig>;

	function update<K extends AnyProviderKey>(
		key: K,
		value: Extract<ProviderConfig, Record<K, unknown>>[K]
	) {
		updateProviderConfig({ [key]: value } as Partial<ProviderConfig>);
	}
</script>

{#snippet keepAlive(minutes: number)}
	<label class="form-control">
		<span class="label-text">{m.ai_tab_ollama_keep_alive_label()}</span>
		<input
			class="input input-bordered w-full"
			type="number"
			min="0"
			step="1"
			value={minutes}
			oninput={(e) => update('keep_alive_minutes', Number(e.currentTarget.value))}
		/>
		<span class="text-sm opacity-70">{m.ai_tab_ollama_keep_alive_hint()}</span>
	</label>
{/snippet}

<div class="flex flex-col gap-3">
	<p class="text-sm opacity-70">{m.ai_tab_about()}</p>
	<div class="rounded-box bg-base-200 flex flex-wrap items-center gap-3 p-3 text-sm">
		<p class="min-w-48 flex-1">{isAiNeeded() ? m.ai_setup_guide() : m.ai_setup_change_guide()}</p>
		<button class="btn btn-sm" class:btn-primary={isAiNeeded()} type="button" onclick={openAiSetup}>
			{isAiNeeded() ? m.ai_setup_button() : m.ai_setup_change()}
		</button>
	</div>
	<label class="form-control">
		<span class="label-text">{m.ai_tab_provider_label()}</span>
		<select
			class="select select-bordered w-full"
			value={provider.provider}
			onchange={(e) => switchProvider(e.currentTarget.value as ProviderConfig['provider'])}
		>
			{#if !isWailsDesktop() || provider.provider === 'browser'}
				<option value="browser">{m.ai_tab_provider_browser()}</option>
			{/if}
			<option value="ollama">{m.ai_tab_provider_ollama()}</option>
			<option value="huggingface">{m.ai_tab_provider_huggingface()}</option>
			<option value="openrouter">{m.ai_tab_provider_openrouter()}</option>
			<option value="openai_compatible">{m.ai_tab_provider_openai_compatible()}</option>
		</select>
	</label>

	<div class="relative flex flex-col gap-3">
		{#if needsTosAgreement}
			<div class="absolute inset-0 z-10 flex items-start justify-center pt-6">
				<div class="rounded-box bg-base-200 flex max-w-sm flex-col items-center gap-3 p-4 text-center text-sm shadow-lg">
					{#if terms}
						<p>
							{m.ai_tab_sent_to_company({ provider: label })}
							<a class="link break-all" href={terms} target="_blank" rel="noreferrer" use:externalLink>{terms}</a>
						</p>
					{:else}
						<p>{m.ai_tab_sent_to_server()}</p>
					{/if}
					<button class="btn btn-primary" type="button" onclick={() => update('tosAgreed', true)}>
						{terms ? m.ai_tab_tos_agree_button({ provider: label }) : m.ai_tab_understood()}
					</button>
				</div>
			</div>
		{/if}
		<div
			class="flex flex-col gap-3"
			class:blur-sm={needsTosAgreement}
			class:pointer-events-none={needsTosAgreement}
			aria-hidden={needsTosAgreement}
			inert={needsTosAgreement}
		>
	{#if provider.provider === 'openrouter'}
		<label class="form-control">
			<span class="label-text">{m.ai_tab_openrouter_key_label()}</span>
			<input
				class="input input-bordered w-full"
				type="password"
				value={provider.apiKey}
				oninput={(e) => update('apiKey', e.currentTarget.value)}
			/>
			<span class="text-sm opacity-70">{m.ai_tab_stored_locally()}</span>
		</label>
	{:else if provider.provider === 'ollama'}
		<label class="form-control">
			<span class="label-text">{m.ai_tab_ollama_url_label()}</span>
			<input
				class="input input-bordered w-full"
				value={provider.baseUrl}
				oninput={(e) => update('baseUrl', e.currentTarget.value)}
			/>
			<span class="text-sm opacity-70">
				{m.ai_tab_ollama_hint()}
			</span>
		</label>
		{@render keepAlive(provider.keep_alive_minutes)}
	{:else if provider.provider === 'browser'}
		{@render keepAlive(provider.keep_alive_minutes)}
	{:else if provider.provider === 'huggingface'}
		<label class="form-control">
			<span class="label-text">{m.ai_tab_huggingface_key_label()}</span>
			<input
				class="input input-bordered w-full"
				type="password"
				value={provider.apiKey}
				oninput={(e) => update('apiKey', e.currentTarget.value)}
			/>
			<span class="text-sm opacity-70">{m.ai_tab_stored_locally()}</span>
		</label>
	{:else}
		<label class="form-control">
			<span class="label-text">{m.ai_tab_openai_compatible_url_label()}</span>
			<input
				class="input input-bordered w-full"
				placeholder="https://api.example.com/v1"
				value={provider.baseUrl}
				oninput={(e) => update('baseUrl', e.currentTarget.value)}
			/>
			<span class="text-sm opacity-70">{m.ai_tab_openai_compatible_url_hint()}</span>
		</label>
		<label class="form-control">
			<span class="label-text">{m.ai_tab_openai_compatible_key_label()}</span>
			<input
				class="input input-bordered w-full"
				type="password"
				value={provider.apiKey}
				oninput={(e) => update('apiKey', e.currentTarget.value)}
			/>
			<span class="text-sm opacity-70">{m.ai_tab_openai_compatible_key_hint()}</span>
		</label>
	{/if}

	<label class="form-control">
		<span class="label-text">{m.ai_tab_model_label()}</span>
		<input
			class="input input-bordered w-full"
			value={provider.model}
			oninput={(e) => update('model', e.currentTarget.value)}
		/>
		{#if provider.provider === 'browser'}
			<span class="text-sm opacity-70">{m.ai_tab_browser_model_hint()}</span>
		{/if}
	</label>

	<label class="label cursor-pointer justify-start gap-3">
		<input
			type="checkbox"
			class="checkbox"
			checked={provider.disable_thinking}
			onchange={(e) => update('disable_thinking', e.currentTarget.checked)}
		/>
		<span>
			<span class="label-text">{m.ai_tab_disable_thinking_label()}</span>
			<span class="block whitespace-normal text-sm opacity-70">{m.ai_tab_disable_thinking_hint()}</span>
		</span>
	</label>

	<div class="flex flex-col items-start gap-2">
		<button class="btn btn-sm" type="button" disabled={testing !== null} onclick={handleTest}>
			{testing ? m.ai_tab_testing() : m.ai_tab_test()}
		</button>
		{#if result?.problem}
			<p class="text-error text-sm">{result.problem.message}</p>
			{#if result.problem.details}
				<details class="max-w-full text-sm opacity-70">
					<summary class="cursor-pointer">{m.ai_error_details()}</summary>
					<p class="break-words">{result.problem.details}</p>
				</details>
			{/if}
		{:else if result}
			<p class="text-success text-sm">{m.ai_tab_test_ok()}</p>
		{/if}
	</div>

	{#if isOwn && getEngine()?.erasable}
		<button class="btn btn-sm self-start" type="button" onclick={handleEraseEngine}>{m.ai_tab_erase_engine()}</button>
	{/if}

	<div class="collapse-arrow bg-base-200 collapse">
		<input type="checkbox" />
		<div class="collapse-title font-semibold">{m.ai_tab_advanced_heading()}</div>
		<div class="collapse-content flex flex-col gap-3">
			<div class="grid grid-cols-2 gap-3">
				{#each advanced as field (field.key)}
					{@const used = field.providers?.includes(provider.provider) ?? true}
					<label class="form-control">
						<span class="label-text">{field.label()}</span>
						<input
							class="input input-bordered w-full"
							type="number"
							step={field.step}
							min={field.min}
							max={field.max}
							value={provider[field.key]}
							oninput={(e) => update(field.key, Number(e.currentTarget.value))}
							disabled={!used}
						/>
						<span class="block text-xs opacity-70">{used ? field.hint() : m.ai_tab_not_used()}</span>
					</label>
				{/each}
				<label class="form-control">
					<span class="label-text">{m.ai_tab_request_timeout_label()}</span>
					<input
						class="input input-bordered"
						type="number"
						min="0"
						step="1"
						value={provider.request_timeout_seconds}
						oninput={(e) => update('request_timeout_seconds', Number(e.currentTarget.value))}
					/>
					<span class="block text-xs opacity-70">{m.ai_tab_request_timeout_hint()}</span>
				</label>
			</div>
			<button
				class="btn btn-sm self-start"
				type="button"
				onclick={() => resetAdvancedProviderDefaults()}
			>
				{m.ai_tab_reset_defaults()}
			</button>
		</div>
	</div>
		</div>
	</div>
</div>
