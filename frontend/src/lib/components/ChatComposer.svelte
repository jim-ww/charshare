<script lang="ts">
	import { tick, untrack } from "svelte";
	import type { Chat, Character } from "$lib/types";
	import {
		sendMessage,
		continueChat,
		generateUserDraft,
		promptFields,
	} from "$lib/ai/chat";
	import { setChatDraft, getActivePath } from "$lib/state/chats.svelte";
	import { countTokens, formatTokenCount } from "$lib/ai/tokens.svelte";
	import { getPersona } from "$lib/state/personas.svelte";
	import { run } from "$lib/storage";
	import { getChatGenerationError, setChatGenerationError } from "$lib/state/chatGenerationError.svelte";
	import { endChatGeneration, isChatGenerating, startChatGeneration, stopChatGeneration } from "$lib/state/chatGeneration.svelte";
	import { m } from '$lib/paraglide/messages.js';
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

	// `error` (local) covers mic/transcription failures, which only ever
	// happen here; `getChatGenerationError` also picks up regenerate/continue/
	// edit-resend failures from ChatBubble, surfacing them in this same place
	// instead of a per-message action failing with nothing shown at all.
	const displayError = $derived(error || getChatGenerationError(chat.id));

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

	async function handleSend(event: SubmitEvent) {
		event.preventDefault();
		if (sending) {
			stopChatGeneration(chat.id);
			return;
		}
		const trimmed = content.trim();
		// Clear the box the moment the send goes out, so it doesn't sit there
		// while the AI replies — restored below if the send doesn't pan out.
		const backup = content;
		if (trimmed) content = "";
		const controller = startChatGeneration(chat.id);
		setChatGenerationError(chat.id, null);
		try {
			if (trimmed) {
				await sendMessage(chat, character, trimmed, {
					signal: controller.signal,
				});
			} else {
				await continueChat(chat, character, {
					signal: controller.signal,
				});
			}
			historyIndex = -1;
			draftBackup = "";
		} catch (err) {
			content = backup;
			if (
				!(
					err instanceof DOMException &&
					err.name === "AbortError"
				)
			) {
				setChatGenerationError(
					chat.id,
					m.error_generic({
						message: err instanceof Error ? err.message : String(err),
					}),
				);
			}
		} finally {
			endChatGeneration(chat.id);
		}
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
		const controller = startChatGeneration(chat.id);
		generatingDraft = true;
		setChatGenerationError(chat.id, null);
		try {
			content = await generateUserDraft(chat, character, { signal: controller.signal });
			historyIndex = -1;
			draftBackup = "";
		} catch (err) {
			if (
				!(
					err instanceof DOMException &&
					err.name === "AbortError"
				)
			) {
				setChatGenerationError(
					chat.id,
					m.error_generic({
						message: err instanceof Error ? err.message : String(err),
					}),
				);
			}
		} finally {
			generatingDraft = false;
			endChatGeneration(chat.id);
		}
	}
</script>

<form
	class="flex flex-col gap-2 p-3"
	onsubmit={handleSend}
>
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
		<button
			class="btn btn-md btn-primary btn-soft btn-circle absolute right-2 bottom-2 md:btn-sm"
			type="submit"
			aria-label={sending ? m.chat_composer_stop() : m.chat_composer_send()}
		>
			{#if sending}
				<svg
					viewBox="0 0 24 24"
					width="16"
					height="16"
					fill="currentColor"
					aria-hidden="true"
				>
					<rect
						x="6"
						y="6"
						width="12"
						height="12"
						rx="1.5"
					/>
				</svg>
			{:else}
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
			{/if}
		</button>
	</div>
	{#if contextSize > 0 && historyTokens > 0}
		<p
			class="text-right text-xs opacity-50"
			class:text-warning={promptTokens > contextSize}
			title={m.chat_composer_token_usage_hint()}
		>
			{m.chat_composer_token_usage({
				used: formatTokenCount(promptTokens),
				total: formatTokenCount(contextSize),
			})}
		</p>
	{/if}
	{#if displayError}
		<p class="text-error text-sm">{displayError}</p>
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
