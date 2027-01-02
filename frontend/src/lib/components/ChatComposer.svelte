<script lang="ts">
	import { tick, untrack } from "svelte";
	import type { Chat, Character } from "$lib/types";
	import {
		sendMessage,
		continueChat,
		generateUserDraft,
		promptFields,
	} from "$lib/ai/chat";
	import { setChatDraft, getActivePath, getChat } from "$lib/state/chats.svelte";
	import { countTokens, formatTokenCount } from "$lib/ai/tokens.svelte";
	import { getPersona } from "$lib/state/personas.svelte";
	import { run } from "$lib/storage";
	import { getChatGenerationError } from "$lib/state/chatGenerationError.svelte";
	import { isChatGenerating, runChatGeneration, stopChatGeneration } from "$lib/state/chatGeneration.svelte";
	import { m } from '$lib/paraglide/messages.js';
	import AiSetupProgress from "$lib/components/AiSetupProgress.svelte";
	import { checkAiNeeded, getSetupJob, isAiNeeded, openAiSetup } from "$lib/state/aiSetup.svelte";
	import { isSettingsOpen } from "$lib/state/settingsModal.svelte";
	import AiErrorMessage from "$lib/components/AiErrorMessage.svelte";
	import ConfirmDialog from "$lib/components/ConfirmDialog.svelte";
	import { startMicRecording, type MicRecording } from "$lib/audio/recordMic";
	import {
		transcribe,
		preloadModel,
		WHISPER_MODELS,
		type WhisperModelSize,
	} from "$lib/asr/whisperClient";
	import { getPreferences, updatePreferences } from "$lib/state/preferences.svelte";
	import { isWailsDesktop } from "$lib/wails";

	interface Props {
		chat: Chat;
		character: Character;
	}

	let { chat, character }: Props = $props();

	let content = $state("");
	const sending = $derived(isChatGenerating(chat.id));
	// "Generate for me" shares the same per-chat generation slot as
	// send/continue/regenerate (see chatGeneration.svelte.ts) — only one can
	// run at a time, and this tracks specifically whether *this* button is the
	// one that started it, so clicking it again while it's running stops it
	// instead of the composer's own send/continue path.
	let generatingDraft = $state(false);
	let error = $state<string | null>(null);
	let loadedDraftFor: string | null = null;

	// Mic transcription is disabled in the Wails desktop app for now — it
	// triggers an unresolved native memory leak specific to WebKitGTK (not
	// reproducible in Firefox with identical code, and not explained by any
	// fix attempted so far: audio-graph node reuse, GPU-process disabling,
	// worker recycling). Browser usage is unaffected.
	const micSupported =
		typeof navigator !== "undefined" &&
		!!navigator.mediaDevices?.getUserMedia &&
		!isWailsDesktop();
	let micRecording: MicRecording | null = null;
	let listening = $state(false);
	let transcribing = $state(false);
	let showMicConsent = $state(false);
	// The model the consent dialog's radios currently have selected — seeded
	// from the saved preference each time the dialog opens, so re-opening it
	// doesn't lose an earlier in-dialog choice's effect on the preference.
	let consentModelSize = $state<WhisperModelSize>("tiny");
	// null = not downloading; a number = download in progress, percent complete
	let downloadProgress = $state<number | null>(null);
	const whisperModelSizes = Object.keys(WHISPER_MODELS) as WhisperModelSize[];

	// Up/down arrow history navigation over the user's own past messages
	// (oldest to newest). -1 means "showing the draft"; 0 is the most recent
	// past message, counting back from there. Reset whenever the chat
	// changes or the user types, so navigation always starts from "newest".
	let historyIndex = $state(-1);
	let draftBackup = "";
	const userHistory = $derived(
		getActivePath(chat)
			.filter((m) => m.role === "user")
			.map((m) => m.content),
	);

	// Also has failures of the actions at each message, see ChatBubble.
	const problem = $derived(getChatGenerationError(chat.id));

	const settingUp = $derived((getSetupJob()?.kind ?? "other") !== "other");
	const provider = $derived(getPreferences().provider.provider);
	const aiConfigured = $derived(getPreferences().aiConfigured);

	// Not while the user is still changing the settings.
	$effect(() => {
		void provider;
		void aiConfigured;
		if (!isSettingsOpen()) untrack(() => void checkAiNeeded());
	});

	// Live "context usage" readout — the system prompt, full history, and the
	// not-yet-sent draft, against the active provider's configured
	// context_size. Purely informational: the actual request sent when
	// submitting is separately trimmed to fit if it would overflow regardless
	// of whether this is shown.
	let historyTokens = $state(0);
	let draftTokens = $state(0);
	const promptTokens = $derived(historyTokens + draftTokens);
	const contextSize = $derived(getPreferences().provider.context_size);

	// Changes only with what the model would get, as `chat` itself changes with
	// every keystroke.
	const historyKey = $derived(
		JSON.stringify([
			chat.id,
			promptFields(character),
			getPersona(chat.persona_id ?? "")?.description,
			getActivePath(chat).map((m) => [m.id, m.updated_at]),
		]),
	);

	$effect(() => {
		void historyKey;
		if (sending) return;
		return latest(
			untrack(() => run<number>("ai.chatTokens", { chatId: chat.id, character: promptFields(character) })),
			(count) => (historyTokens = count),
		);
	});

	$effect(() => latest(countTokens([content]), ([count]) => (draftTokens = count)));

	/** Uses a result unless the effect has run again before it arrives. */
	function latest<T>(result: Promise<T>, use: (value: T) => void): () => void {
		let outdated = false;
		result.then((value) => !outdated && use(value), console.error);
		return () => (outdated = true);
	}

	// The composer stays mounted while navigating between chats (same route,
	// different :id param), so `content` needs re-syncing to the new chat's
	// saved draft rather than carrying over the previous chat's text.
	$effect(() => {
		if (chat.id !== loadedDraftFor) {
			untrack(() => {
				content = chat.draft;
				loadedDraftFor = chat.id;
				historyIndex = -1;
				draftBackup = "";
			});
		}
	});

	$effect(() => {
		const text = content;
		untrack(() => setChatDraft(chat.id, text));
	});

	// The Send button takes the place of Stop when a reply ends, so a click
	// meant for Stop could send what's in the box.
	let endedAt = 0;
	$effect(() => {
		if (!sending) endedAt = Date.now();
	});

	const lastMessage = $derived(getActivePath(chat).at(-1));
	const unanswered = $derived(!sending && lastMessage?.role === "user");

	async function handleSend(event: SubmitEvent) {
		event.preventDefault();
		const text = content.trim();
		if (!text || sending) return;
		const { id } = chat;
		const messageCount = chat.messages.length;
		content = "";
		historyIndex = -1;
		draftBackup = "";
		const done = await runChatGeneration(id, (signal) => sendMessage(chat, character, text, { signal }));
		// The chat keeps the message even if there's no reply, so it only goes
		// back to the box if it couldn't be added.
		if (done || (getChat(id)?.messages.length ?? 0) > messageCount) return;
		if (chat.id !== id) setChatDraft(id, text);
		else if (!content) content = text;
	}

	/** Lets the character write without a new message from the user. */
	function requestReply() {
		return runChatGeneration(chat.id, (signal) => continueChat(chat, character, { signal }));
	}

	function handleKeydown(event: KeyboardEvent) {
		if (event.key === "Enter" && !event.shiftKey) {
			event.preventDefault();
			handleSend(
				new SubmitEvent("submit", { cancelable: true }),
			);
			return;
		}
		if (event.key === "ArrowUp" || event.key === "ArrowDown") {
			const textarea =
				event.currentTarget as HTMLTextAreaElement;
			// Only hijack the arrow keys at the very start/end of the text (no
			// selection), so navigating within a multi-line draft still works.
			const atStart =
				textarea.selectionStart === 0 &&
				textarea.selectionEnd === 0;
			const atEnd =
				textarea.selectionStart === content.length &&
				textarea.selectionEnd === content.length;
			if (event.key === "ArrowUp" && atStart) {
				event.preventDefault();
				navigateHistory("up", textarea);
			} else if (event.key === "ArrowDown" && atEnd) {
				event.preventDefault();
				navigateHistory("down", textarea);
			}
		}
	}

	function navigateHistory(
		direction: "up" | "down",
		textarea: HTMLTextAreaElement,
	) {
		const history = userHistory;
		if (direction === "up") {
			if (historyIndex + 1 >= history.length) return;
			if (historyIndex === -1) draftBackup = content;
			historyIndex += 1;
			content = history[history.length - 1 - historyIndex];
		} else {
			if (historyIndex === -1) return;
			historyIndex -= 1;
			content =
				historyIndex === -1
					? draftBackup
					: history[
							history.length -
								1 -
								historyIndex
						];
		}
		void tick().then(() => {
			const pos = content.length;
			textarea.setSelectionRange(pos, pos);
		});
	}

	function handleInput() {
		// Manual typing means the box no longer reflects a history entry —
		// treat whatever's there now as the draft going forward.
		historyIndex = -1;
	}

	async function handleMicClick() {
		if (listening) {
			await stopRecording();
			return;
		}
		if (!getPreferences().whisperConsentGiven) {
			consentModelSize = getPreferences().whisperModelSize;
			showMicConsent = true;
			return;
		}
		// Already consented: preloadModel resolves quickly (and reports 100%
		// almost immediately) when the model is already cached, so this is a
		// no-op download bar in the common case, not a repeat prompt.
		await downloadModelThenRecord();
	}

	async function startRecording() {
		error = null;
		try {
			micRecording = await startMicRecording(
				getPreferences().micSilenceTimeoutMs,
				() => {
					// Only auto-stop if this is still the active recording — a
					// stale silence callback can fire after the user already
					// pressed stop manually.
					if (listening) void stopRecording();
				},
			);
			listening = true;
		} catch (err) {
			// Log the real DOMException (name + message) rather than
			// collapsing everything into one generic string — getUserMedia
			// failures span permission denial, no device found, GStreamer
			// backend issues, etc., and only the real error tells them apart.
			console.error("getUserMedia failed:", err);
			error = m.chat_composer_mic_error_permission();
		}
	}

	async function stopRecording() {
		const recording = micRecording;
		micRecording = null;
		listening = false;
		if (!recording) return;
		transcribing = true;
		try {
			const audio = await recording.stop();
			const text = await transcribe(audio, getPreferences().whisperModelSize);
			if (text) {
				content = content ? content.trimEnd() + " " + text : text;
				historyIndex = -1;
			}
		} catch (err) {
			error = m.chat_composer_mic_error_transcribe({
				message: err instanceof Error ? err.message : String(err),
			});
		} finally {
			transcribing = false;
		}
	}

	async function handleMicConsentConfirm() {
		showMicConsent = false;
		await updatePreferences({ whisperConsentGiven: true, whisperModelSize: consentModelSize });
		await downloadModelThenRecord();
	}

	function handleMicConsentCancel() {
		showMicConsent = false;
	}

	async function downloadModelThenRecord() {
		error = null;
		downloadProgress = 0;
		try {
			await preloadModel(getPreferences().whisperModelSize, (percent) => {
				downloadProgress = percent;
			});
		} catch (err) {
			downloadProgress = null;
			error = m.chat_composer_mic_error_transcribe({
				message: err instanceof Error ? err.message : String(err),
			});
			return;
		}
		downloadProgress = null;
		await startRecording();
	}

	async function handleGenerateForMe() {
		if (sending) {
			stopChatGeneration(chat.id);
			return;
		}
		generatingDraft = true;
		await runChatGeneration(chat.id, async (signal) => {
			content = await generateUserDraft(chat, character, { signal });
			historyIndex = -1;
			draftBackup = "";
		});
		generatingDraft = false;
	}
</script>

<form
	class="flex flex-col gap-2 p-3"
	onsubmit={handleSend}
>
	{#if settingUp}
		<div class="rounded-box bg-base-200 flex flex-wrap items-center gap-3 p-3">
			<div class="min-w-48 flex-1"><AiSetupProgress /></div>
			<button class="btn btn-sm" type="button" onclick={openAiSetup}>{m.ai_setup_show()}</button>
		</div>
	{:else if problem}
		<AiErrorMessage {problem} />
	{:else if isAiNeeded()}
		<div class="rounded-box bg-base-200 flex flex-wrap items-center gap-3 p-3 text-sm">
			<p class="min-w-48 flex-1">{m.ai_setup_card()}</p>
			<button class="btn btn-sm btn-primary" type="button" onclick={openAiSetup}>{m.ai_setup_button()}</button>
		</div>
	{/if}
	{#if unanswered}
		<div class="flex flex-wrap items-center gap-2 text-sm">
			<span class="opacity-70">{m.chat_composer_unanswered({ name: character.name })}</span>
			<button class="btn btn-sm btn-primary btn-soft" type="button" onclick={requestReply}>
				{m.chat_composer_get_reply()}
			</button>
		</div>
	{/if}
	<div class="relative">
		<textarea
			class="textarea textarea-bordered w-full pb-14 md:pb-10"
			rows="4"
			placeholder={m.chat_composer_placeholder()}
			bind:value={content}
			onkeydown={handleKeydown}
			oninput={handleInput}
		></textarea>
		<button
			class="btn btn-md btn-circle btn-ghost absolute bottom-2 left-2 md:btn-sm"
			type="button"
			disabled={sending && !generatingDraft}
			aria-label={generatingDraft
				? m.chat_composer_stop()
				: m.chat_composer_generate_for_me()}
			title={generatingDraft ? m.chat_composer_stop() : m.chat_composer_generate_for_me()}
			onclick={handleGenerateForMe}
		>
			{#if generatingDraft}
				<svg viewBox="0 0 24 24" width="14" height="14" fill="currentColor" aria-hidden="true">
					<rect x="6" y="6" width="12" height="12" rx="1.5" />
				</svg>
			{:else}
				<svg
					viewBox="0 0 24 24"
					width="18"
					height="18"
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					stroke-linecap="round"
					stroke-linejoin="round"
					aria-hidden="true"
				>
					<path
						d="M12 3v3M12 18v3M3 12h3M18 12h3M5.6 5.6l2.1 2.1M16.3 16.3l2.1 2.1M18.4 5.6l-2.1 2.1M7.7 16.3l-2.1 2.1"
					/>
				</svg>
			{/if}
		</button>
		{#if micSupported}
			<button
				class="btn btn-md btn-circle btn-ghost absolute bottom-2 left-16 md:btn-sm md:left-12"
				class:text-error={listening}
				type="button"
				disabled={transcribing || downloadProgress !== null}
				aria-label={listening
					? m.chat_composer_mic_stop()
					: m.chat_composer_mic_start()}
				title={downloadProgress !== null
					? m.chat_composer_mic_downloading({ percent: downloadProgress })
					: transcribing
						? m.chat_composer_mic_transcribing()
						: listening
							? m.chat_composer_mic_recording()
							: m.chat_composer_mic_start()}
				onclick={handleMicClick}
			>
				{#if downloadProgress !== null}
					<div
						class="radial-progress text-xs"
						style="--value:{downloadProgress}; --size:1.1rem; --thickness: 2px;"
						role="progressbar"
						aria-valuenow={downloadProgress}
					></div>
				{:else if transcribing}
					<span class="loading loading-spinner loading-xs"
					></span>
				{:else if listening}
					<span class="loading loading-ring loading-xs text-error"
					></span>
				{:else}
					<svg
						viewBox="0 0 24 24"
						width="18"
						height="18"
						fill="none"
						stroke="currentColor"
						stroke-width="2"
						stroke-linecap="round"
						stroke-linejoin="round"
						aria-hidden="true"
					>
						<rect
							x="9"
							y="2"
							width="6"
							height="11"
							rx="3"
						/>
						<path d="M5 10v1a7 7 0 0 0 14 0v-1" />
						<path d="M12 18v3M9 21h6" />
					</svg>
				{/if}
			</button>
		{/if}
		{#if sending}
			<button
				class="btn btn-md btn-primary btn-soft absolute right-2 bottom-2 md:btn-sm"
				type="button"
				onclick={() => stopChatGeneration(chat.id)}
			>
				<svg viewBox="0 0 24 24" width="16" height="16" fill="currentColor" aria-hidden="true">
					<rect x="6" y="6" width="12" height="12" rx="1.5" />
				</svg>
				{m.chat_composer_stop()}
			</button>
		{:else}
			<button
				class="btn btn-md btn-primary btn-soft btn-circle absolute right-2 bottom-2 md:btn-sm"
				type="submit"
				disabled={!content.trim()}
				aria-label={m.chat_composer_send()}
				title={m.chat_composer_send()}
				onclick={(event) => Date.now() - endedAt < 500 && event.preventDefault()}
			>
				<svg
					viewBox="0 0 24 24"
					width="16"
					height="16"
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					stroke-linecap="round"
					stroke-linejoin="round"
					aria-hidden="true"
				>
					<path d="M12 19V5" />
					<path d="M5 12l7-7 7 7" />
				</svg>
			</button>
		{/if}
	</div>
	<div class="flex items-center gap-2">
		{#if !sending && lastMessage?.role === "character" && !content.trim()}
			<button class="btn btn-xs btn-ghost" type="button" onclick={requestReply}>
				{m.chat_composer_another_message({ name: character.name })}
			</button>
		{/if}
		{#if contextSize > 0 && historyTokens > 0}
			<p
				class="ml-auto text-right text-xs opacity-50"
				class:text-warning={promptTokens > contextSize}
				title={m.chat_composer_token_usage_hint()}
			>
				{m.chat_composer_token_usage({
					used: formatTokenCount(promptTokens),
					total: formatTokenCount(contextSize),
				})}
			</p>
		{/if}
	</div>
	{#if error}
		<p class="text-error text-sm">{error}</p>
	{/if}
</form>

<ConfirmDialog
	open={showMicConsent}
	title={m.chat_composer_mic_consent_title()}
	message={m.chat_composer_mic_consent_message({
		sizeMB: WHISPER_MODELS[consentModelSize].approxSizeMB,
	})}
	confirmLabel={m.chat_composer_mic_consent_confirm()}
	onconfirm={handleMicConsentConfirm}
	oncancel={handleMicConsentCancel}
>
	<div class="flex flex-col gap-1">
		{#each whisperModelSizes as size (size)}
			<label class="flex cursor-pointer items-center gap-2">
				<input
					type="radio"
					name="mic-consent-model-size"
					class="radio radio-sm"
					checked={consentModelSize === size}
					onchange={() => (consentModelSize = size)}
				/>
				<span class="text-sm">
					{size === "tiny"
						? m.general_tab_whisper_model_tiny_label()
						: m.general_tab_whisper_model_base_label()}
				</span>
			</label>
		{/each}
	</div>
</ConfirmDialog>
