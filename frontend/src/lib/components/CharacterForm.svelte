<script lang="ts">
	import { onMount, untrack } from "svelte";
	import { beforeNavigate, goto } from "$app/navigation";
	import { gotoAfterDialog } from "$lib/dialogNavigation";
	import ConfirmDialog from "./ConfirmDialog.svelte";
	import type { Character, CharacterDraft, MediaItem } from "$lib/types";
	import { inferMediaType } from "$lib/types/media";
	import CharacterImageViewer from "./CharacterImageViewer.svelte";
	import TagCollapse from "./TagCollapse.svelte";
	import GenerateFieldButton from "./GenerateFieldButton.svelte";
	import type { CharacterFieldContext } from "$lib/ai/characterFieldGenerate";
	import { isAccountRegistered } from "$lib/state/auth.svelte";
	import { openSettings } from "$lib/state/settingsModal.svelte";
	import { LANGUAGES } from "$lib/languages";
	import defaults from "$lib/core/gen/defaults.json";
	import { characterTokens } from "$lib/ai/tokens.svelte";
	import { m } from '$lib/paraglide/messages.js';

	interface Props {
		initial?: Character;
		draft?: CharacterDraft;
		submitLabel: string;
		/** Returns false if the user decided not to save. */
		onsubmit: (draft: CharacterDraft) => Promise<boolean | void>;
		localOnly?: boolean;
		showLocalOnlyToggle?: boolean;
		cancelHref: string;
	}

	let {
		initial,
		draft,
		submitLabel,
		onsubmit,
		localOnly = $bindable(true),
		showLocalOnlyToggle = false,
		cancelHref,
	}: Props = $props();
	const registered = $derived(isAccountRegistered());

	let name = $state(untrack(() => initial?.name ?? draft?.name ?? ""));
	let mediaRows = $state<MediaItem[]>(
		untrack(() => [...((initial ?? draft)?.media ?? [])]),
	);
	let viewerIndex = $state(0);
	// Typing must not request each unfinished address.
	let previewUrls = $state<string[]>([]);
	const previewMedia = $derived(
		mediaRows.map((row) => ({ url: row.url.trim(), type: row.type })).filter((row) => previewUrls.includes(row.url)),
	);

	function updatePreview() {
		previewUrls = mediaRows.map((row) => row.url.trim()).filter((url) => URL.canParse(url));
	}
	untrack(updatePreview);

	function addImageUrl() {
		mediaRows.push({ url: "", type: "image" });
	}

	function removeImageUrl(index: number) {
		mediaRows.splice(index, 1);
	}

	function setMediaUrl(index: number, url: string) {
		mediaRows[index] = { url, type: inferMediaType(url) };
	}

	// The viewer skips empty and unfinished rows.
	function showInViewer(index: number) {
		const url = mediaRows[index]?.url.trim();
		if (!url) return;
		updatePreview();
		viewerIndex = mediaRows
			.slice(0, index)
			.filter((row) => previewUrls.includes(row.url.trim())).length;
	}

	// Pointer-event driven rather than native HTML5 drag-and-drop
	// (draggable/dragstart/dragover/drop): the packaged Wails app's WebKitGTK
	// webview doesn't implement HTML5 DnD, so the row handle never even
	// starts a drag there — pointer events work identically across the
	// browser build and every native webview.
	let draggedImageIndex = $state<number | null>(null);
	let dragOverImageIndex = $state<number | null>(null);
	let imageRowEls: (HTMLDivElement | null)[] = [];

	function handleImageDragStart(event: PointerEvent, index: number) {
		event.preventDefault();
		draggedImageIndex = index;
		dragOverImageIndex = index;
	}

	function handleImageDragMove(event: PointerEvent) {
		if (draggedImageIndex === null) return;
		for (const [i, el] of imageRowEls.entries()) {
			if (!el) continue;
			const rect = el.getBoundingClientRect();
			if (event.clientY >= rect.top && event.clientY <= rect.bottom) {
				dragOverImageIndex = i;
				break;
			}
		}
	}

	function handleImageDragEnd() {
		if (
			draggedImageIndex !== null &&
			dragOverImageIndex !== null &&
			draggedImageIndex !== dragOverImageIndex
		) {
			const [moved] = mediaRows.splice(draggedImageIndex, 1);
			mediaRows.splice(dragOverImageIndex, 0, moved);
		}
		draggedImageIndex = null;
		dragOverImageIndex = null;
	}
	let description = $state(
		untrack(() => initial?.description ?? draft?.description ?? ""),
	);
	let personality = $state(
		untrack(() => initial?.personality ?? draft?.personality ?? ""),
	);
	let scenario = $state(
		untrack(() => initial?.scenario ?? draft?.scenario ?? ""),
	);
	let selectedTags = $state<Set<string>>(
		untrack(() => new Set((initial ?? draft)?.tags ?? [])),
	);
	let tagGuidelinesEl = $state<HTMLDialogElement>();

	function toggleTag(tag: string) {
		const next = new Set(selectedTags);
		if (next.has(tag)) next.delete(tag);
		else next.add(tag);
		selectedTags = next;
	}

	let nsfw = $state(untrack(() => initial?.nsfw ?? draft?.nsfw ?? false));
	let language = $state(
		untrack(() => initial?.language || draft?.language || "en"),
	);
	let systemPrompt = $state(
		untrack(
			() =>
				initial?.system_prompt ??
				draft?.system_prompt ??
				"",
		),
	);
	let firstMessage = $state(
		untrack(
			() =>
				initial?.first_message ??
				draft?.first_message ??
				"",
		),
	);
	let alternateGreetings = $state<string[]>(
		untrack(() =>
			(initial ?? draft)?.alternate_greetings.length
				? [...(initial ?? draft)!.alternate_greetings]
				: [],
		),
	);
	let commentsEnabled = $state(
		untrack(
			() =>
				initial?.comments_enabled ??
				draft?.comments_enabled ??
				true,
		),
	);
	let slideshowEnabled = $state(
		untrack(
			() =>
				initial?.slideshow_enabled ??
				draft?.slideshow_enabled ??
				false,
		),
	);

	function addGreeting() {
		alternateGreetings.push("");
	}

	function removeGreeting(index: number) {
		alternateGreetings.splice(index, 1);
	}

	let exampleDialogues = $state<string[]>(
		untrack(() =>
			(initial ?? draft)?.example_dialogues.length
				? [...(initial ?? draft)!.example_dialogues]
				: [],
		),
	);

	function addExampleDialogue() {
		exampleDialogues.push("");
	}

	function removeExampleDialogue(index: number) {
		exampleDialogues.splice(index, 1);
	}

	function fieldContext(): CharacterFieldContext {
		return {
			name,
			tags: [...selectedTags],
			description,
			personality,
			scenario,
			first_message: firstMessage,
			alternate_greetings: alternateGreetings,
			example_dialogues: exampleDialogues,
		};
	}

	function applyGeneratedTags(tags: string) {
		selectedTags = new Set([...selectedTags, ...tags.split(",").filter(Boolean)]);
	}

	const tokens = characterTokens(() => ({
		description,
		personality,
		scenario,
		system_prompt: systemPrompt,
		first_message: firstMessage,
		alternate_greetings: alternateGreetings,
		example_dialogues: exampleDialogues,
	}));

	// Generous cap on the whole published character record, mainly to catch
	// someone pasting a novel into a text field — not a fine-grained budget.
	const MAX_CHARACTER_JSON_BYTES = 50_000;

	let saving = $state(false);
	let error = $state<string | null>(null);

	// Snapshot of every editable field, used to detect unsaved changes so we
	// can warn before the user navigates away or closes the tab.
	function snapshot(): string {
		return JSON.stringify({
			name,
			mediaRows,
			description,
			personality,
			scenario,
			tags: [...selectedTags].sort(),
			nsfw,
			language,
			systemPrompt,
			firstMessage,
			alternateGreetings,
			exampleDialogues,
			commentsEnabled,
			slideshowEnabled,
		});
	}

	// `savedSnapshot` must be `$state`, not a plain variable — `isDirty` is a
	// memoized `$derived` that only recomputes when a *tracked reactive*
	// dependency changes. A plain `let` reassignment doesn't invalidate that
	// memo, so `isDirty` would keep returning its last cached value even
	// after `savedSnapshot` was updated to match the current form (this was
	// exactly why confirming "Leave page?" did nothing — isDirty stayed
	// stuck true, so the replayed navigation kept re-triggering the guard).
	let savedSnapshot = $state(untrack(() => snapshot()));
	const isDirty = $derived(snapshot() !== savedSnapshot);

	// `beforeNavigate` must decide synchronously, so it can't await our modal.
	// Cancel the navigation up front, show the modal, then replay the same
	// navigation via `goto` if the user confirms (bypassing the guard since
	// `savedSnapshot` is reset first).
	let pendingNavigationUrl = $state<URL | null>(null);

	beforeNavigate((navigation) => {
		if (!isDirty || pendingNavigationUrl) return;
		if (navigation.to?.url) {
			navigation.cancel();
			pendingNavigationUrl = navigation.to.url;
		}
	});

	function cancel() {
		goto(cancelHref);
	}

	function confirmNavigation() {
		const url = pendingNavigationUrl;
		pendingNavigationUrl = null;
		if (!url) return;
		savedSnapshot = snapshot();
		gotoAfterDialog(url);
	}

	onMount(() => {
		function handleBeforeUnload(event: BeforeUnloadEvent) {
			if (!isDirty) return;
			event.preventDefault();
		}
		window.addEventListener("beforeunload", handleBeforeUnload);
		return () =>
			window.removeEventListener(
				"beforeunload",
				handleBeforeUnload,
			);
	});

	async function handleSubmit(event: SubmitEvent) {
		event.preventDefault();
		saving = true;
		error = null;
		const previousSnapshot = savedSnapshot;
		try {
			const trimmedMedia = mediaRows
				.map((m) => ({ url: m.url.trim(), type: m.type }))
				.filter((m) => m.url);
			const invalidImageUrl = trimmedMedia
				.map((m) => m.url)
				.find((u) => !/^https?:\/\//i.test(u));
			if (invalidImageUrl) {
				throw new Error(
					m.char_form_error_image_url({ url: invalidImageUrl.slice(0, 60) }),
				);
			}

			const tags = [...selectedTags];

			const payload: CharacterDraft = {
				id: initial?.id,
				name,
				media: trimmedMedia,
				description,
				personality,
				scenario,
				tags,
				nsfw,
				language,
				system_prompt: systemPrompt,
				first_message: firstMessage,
				alternate_greetings: alternateGreetings
					.map((g) => g.trim())
					.filter(Boolean),
				example_dialogues: exampleDialogues
					.map((g) => g.trim())
					.filter(Boolean),
				comments_enabled: commentsEnabled,
				slideshow_enabled: slideshowEnabled,
			};

			const payloadBytes = new TextEncoder().encode(
				JSON.stringify(payload),
			).length;
			if (payloadBytes > MAX_CHARACTER_JSON_BYTES) {
				throw new Error(
					m.char_form_error_too_large({
						actualKb: String(Math.round(payloadBytes / 1000)),
						limitKb: String(Math.round(MAX_CHARACTER_JSON_BYTES / 1000)),
					}),
				);
			}

			// Update the snapshot before submitting (not after) since
			// onsubmit navigates away on success, and beforeNavigate would
			// otherwise still see stale isDirty state from before this await.
			savedSnapshot = snapshot();
			if ((await onsubmit(payload)) === false) savedSnapshot = previousSnapshot;
		} catch (err) {
			savedSnapshot = previousSnapshot;
			error = m.error_generic({
				message: err instanceof Error ? err.message : String(err),
			});
		} finally {
			saving = false;
		}
	}
</script>

<svelte:window
	onpointermove={handleImageDragMove}
	onpointerup={handleImageDragEnd}
/>

<form class="mx-auto flex max-w-6xl flex-col gap-6" onsubmit={handleSubmit}>
	<div class="grid grid-cols-1 gap-6 lg:grid-cols-3">
		<div
			class="order-2 flex flex-col gap-3 lg:order-1 lg:col-span-1"
		>
			<div class="form-control">
				<span class="label-text">{m.char_form_image_label()}</span>
				<CharacterImageViewer
					media={previewMedia}
					name={name || "?"}
					bind:index={viewerIndex}
				/>
			</div>
			<label class="form-control">
				<span class="label-text">{m.char_form_name_label()}</span>
				<input
					class="input input-bordered w-full"
					required
					bind:value={name}
					placeholder={m.char_form_name_placeholder()}
				/>
			</label>
			<label class="form-control">
				<span class="label-text">{m.char_form_language_label()}</span>
				<select
					class="select select-bordered w-full"
					required
					bind:value={language}
				>
					{#if language && !LANGUAGES.some(([code]) => code === language)}
						<option value={language}
							>{language} {m.char_form_language_unrecognized()}</option
						>
					{/if}
					{#each LANGUAGES as [code, name] (code)}
						<option value={code}
							>{name}</option
						>
					{/each}
				</select>
			</label>
			<div class="form-control">
				<div class="mb-1 flex items-center justify-end gap-2">
					<GenerateFieldButton
						field="tags"
						getContext={fieldContext}
						onresult={applyGeneratedTags}
					/>
					<button
						type="button"
						class="btn btn-circle btn-ghost btn-xs"
						title={m.char_form_tag_guidelines_title()}
						onclick={() =>
							tagGuidelinesEl?.showModal()}
					>
						?
					</button>
				</div>
				<TagCollapse
					selected={selectedTags}
					ontoggle={toggleTag}
					label={m.char_form_tags_label()}
				/>
			</div>
			<dialog bind:this={tagGuidelinesEl} class="modal">
				<div class="modal-box">
					<h3 class="text-lg font-bold">
						{m.char_form_tag_guidelines_heading()}
					</h3>
					<ul
						class="mt-2 list-disc pl-5 text-sm opacity-80"
					>
						<li>
							{m.char_form_tag_guidelines_lowercase()} <code
								>fantasy</code
							>, {m.char_form_tag_guidelines_not()}
							<code>Fantasy</code>.
						</li>
						<li>
							{m.char_form_tag_guidelines_hyphens()} <code
								>monster-girl</code
							>, {m.char_form_tag_guidelines_not()}
							<code>monster girl</code
							>.
						</li>
						<li>
							{m.char_form_tag_guidelines_separate()}
						</li>
						<li>
							{m.char_form_tag_guidelines_pick()}
						</li>
					</ul>
					<div class="modal-action">
						<button
							type="button"
							class="btn"
							onclick={() =>
								tagGuidelinesEl?.close()}
						>
							{m.char_form_tag_guidelines_got_it()}
						</button>
					</div>
				</div>
				<button
					type="button"
					class="modal-backdrop"
					aria-label={m.char_form_close()}
					onclick={() => tagGuidelinesEl?.close()}
				></button>
			</dialog>
			<label class="flex items-center gap-2">
				<input
					type="checkbox"
					class="checkbox"
					bind:checked={nsfw}
				/>
				<span class="label-text">{m.char_form_nsfw_label()}</span>
			</label>
			<label class="flex items-center gap-2">
				<input
					type="checkbox"
					class="checkbox"
					bind:checked={commentsEnabled}
				/>
				<span class="label-text">{m.char_form_comments_enabled_label()}</span>
			</label>
			{#if mediaRows.filter((m) => m.url.trim()).length > 1}
				<label class="flex items-center gap-2">
					<input
						type="checkbox"
						class="checkbox"
						bind:checked={slideshowEnabled}
					/>
					<span class="label-text">{m.char_form_slideshow_enabled_label()}</span>
				</label>
			{/if}
			{#if showLocalOnlyToggle}
				<label
					class="flex cursor-pointer items-start gap-2"
				>
					<input
						type="checkbox"
						class="checkbox"
						checked={localOnly ||
							!registered}
						disabled={!registered}
						onchange={(e) =>
							(localOnly = (
								e.currentTarget as HTMLInputElement
							).checked)}
					/>
					<span class="label-text">
						{m.char_form_keep_local_only_label()}
					</span>
				</label>
				{#if !registered}
					<p class="text-xs opacity-60">
						{m.char_form_guest_notice_before()}
						<button
							type="button"
							class="link"
							onclick={() =>
								openSettings(
									"account",
								)}
							>{m.char_form_guest_create_account()}</button
						> {m.char_form_guest_notice_after()}
					</p>
				{/if}
			{/if}
		</div>

		<div
			class="order-1 flex flex-col gap-4 lg:order-2 lg:col-span-2"
		>
			<div class="join join-vertical w-full">
				<div
					class="collapse-arrow bg-base-200 border-base-300 join-item collapse border"
				>
					<input type="checkbox" checked />
					<div
						class="collapse-title label-text font-medium"
					>
						{m.char_form_description_heading()}{m.char_form_tokens_suffix({ count: String(tokens.current?.description ?? 0) })}
					</div>
					<div class="collapse-content">
						<GenerateFieldButton
							field="description"
							getContext={fieldContext}
							onresult={(text) => (description = text)}
						/>
						<textarea
							class="textarea textarea-bordered field-sizing-content min-h-24 w-full"
							bind:value={description}
							placeholder={m.char_form_description_placeholder()}
						></textarea>
					</div>
				</div>
				<div
					class="collapse-arrow bg-base-200 border-base-300 join-item collapse border"
				>
					<input type="checkbox" />
					<div
						class="collapse-title label-text font-medium"
					>
						{m.char_form_image_urls_heading()}{mediaRows.length
							? m.char_form_count_suffix({ count: String(mediaRows.length) })
							: ""}
					</div>
					<div class="collapse-content">
						<div class="form-control gap-2">
							<p class="text-sm opacity-70">
								{m.char_form_image_urls_body()} <code
									>https://example.com/image.png</code
								>{m.char_form_image_urls_body_after()}
							</p>
							<div
								class="flex items-center justify-end"
							>
								<button
									type="button"
									class="btn btn-ghost btn-sm"
									onclick={addImageUrl}
								>
									{m.char_form_add_image()}
								</button>
							</div>
							{#if mediaRows.length}
								<p class="text-xs opacity-60">{m.char_form_image_preview_hint()}</p>
							{/if}
							{#each mediaRows as row, i}
								<div
									role="listitem"
									bind:this={imageRowEls[i]}
									class="flex items-center gap-2 {dragOverImageIndex ===
										i &&
									draggedImageIndex !==
										null &&
									draggedImageIndex !==
										i
										? 'border-primary rounded border-2 border-dashed'
										: ''}"
								>
									<button
										type="button"
										class="btn btn-ghost btn-sm cursor-grab touch-none active:cursor-grabbing"
										aria-label={m.char_form_drag_reorder()}
										onpointerdown={(e) =>
											handleImageDragStart(
												e,
												i,
											)}
									>
										⠿
									</button>
									<button
										type="button"
										class="btn btn-ghost btn-sm w-10 tabular-nums"
										aria-label={`${m.char_form_preview_image()} ${i + 1}`}
										onclick={() =>
											showInViewer(
												i,
											)}
									>
										{i +
											1}
									</button>
									<input
										class="input input-bordered w-full"
										value={row.url}
										oninput={(e) =>
											setMediaUrl(
												i,
												(e.currentTarget as HTMLInputElement)
													.value,
											)}
										onchange={updatePreview}
										placeholder={m.char_form_image_url_placeholder()}
									/>
									<select
										class="select select-bordered select-sm w-28"
										bind:value={mediaRows[i].type}
									>
										<option value="image"
											>{m.char_form_media_type_image()}</option
										>
										<option value="video"
											>{m.char_form_media_type_video()}</option
										>
									</select>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										aria-label={m.char_form_remove_image()}
										onclick={() =>
											removeImageUrl(
												i,
											)}
									>
										✕
									</button>
								</div>
							{/each}
						</div>
					</div>
				</div>
				<div
					class="collapse-arrow bg-base-200 border-base-300 join-item collapse border"
				>
					<input type="checkbox" />
					<div
						class="collapse-title label-text font-medium"
					>
						{m.char_form_personality_heading()}{m.char_form_tokens_suffix({ count: String(tokens.current?.personality ?? 0) })}
					</div>
					<div class="collapse-content">
						<GenerateFieldButton
							field="personality"
							getContext={fieldContext}
							onresult={(text) => (personality = text)}
						/>
						<textarea
							class="textarea textarea-bordered field-sizing-content min-h-24 w-full"
							bind:value={personality}
							placeholder={m.char_form_personality_placeholder()}
						></textarea>
					</div>
				</div>
				<div
					class="collapse-arrow bg-base-200 border-base-300 join-item collapse border"
				>
					<input type="checkbox" />
					<div
						class="collapse-title label-text font-medium"
					>
						{m.char_form_scenario_heading()}{m.char_form_tokens_suffix({ count: String(tokens.current?.scenario ?? 0) })}
					</div>
					<div class="collapse-content">
						<GenerateFieldButton
							field="scenario"
							getContext={fieldContext}
							onresult={(text) => (scenario = text)}
						/>
						<textarea
							class="textarea textarea-bordered field-sizing-content min-h-24 w-full"
							bind:value={scenario}
							placeholder={m.char_form_scenario_placeholder()}
						></textarea>
					</div>
				</div>

				<div
					class="collapse-arrow bg-base-200 border-base-300 join-item collapse border"
				>
					<input type="checkbox" />
					<div
						class="collapse-title label-text font-medium"
					>
						{m.char_form_first_message_heading()}{m.char_form_tokens_suffix({ count: String(tokens.current?.first_message ?? 0) })}
					</div>
					<div class="collapse-content">
						<GenerateFieldButton
							field="first_message"
							getContext={fieldContext}
							onresult={(text) => (firstMessage = text)}
						/>
						<textarea
							class="textarea textarea-bordered field-sizing-content min-h-24 w-full"
							bind:value={
								firstMessage
							}
							placeholder="The message {'{{char}}'} sends to open the conversation…"
						></textarea>
					</div>
				</div>

				<div
					class="collapse-arrow bg-base-200 border-base-300 join-item collapse border"
				>
					<input type="checkbox" />
					<div
						class="collapse-title label-text font-medium"
					>
						{m.char_form_alternate_greetings_heading()}{alternateGreetings.length
							? m.char_form_count_suffix({ count: String(alternateGreetings.length) })
							: ""}{m.char_form_tokens_suffix({ count: String(tokens.current?.alternate_greetings ?? 0) })}
					</div>
					<div class="collapse-content">
						<div class="form-control gap-2">
							<div
								class="flex items-center justify-between"
							>
								<span
									class="label-text"
									>{m.char_form_alternate_greetings_heading()}</span
								>
								<div class="flex items-center gap-2">
									<GenerateFieldButton
										field="alternate_greetings"
										getContext={fieldContext}
										onresult={(text) => alternateGreetings.push(text)}
									/>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										onclick={addGreeting}
									>
										{m.char_form_add_greeting()}
									</button>
								</div>
							</div>
							{#each alternateGreetings as _, i}
								<div
									class="flex gap-2"
								>
									<textarea
										class="textarea textarea-bordered field-sizing-content min-h-16 w-full"
										bind:value={
											alternateGreetings[
												i
											]
										}
										placeholder={m.char_form_greeting_placeholder()}

									></textarea>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										aria-label={m.char_form_remove_greeting()}
										onclick={() =>
											removeGreeting(
												i,
											)}
									>
										✕
									</button>
								</div>
							{/each}
						</div>
					</div>
				</div>

				<div
					class="collapse-arrow bg-base-200 border-base-300 join-item collapse border"
				>
					<input type="checkbox" />
					<div
						class="collapse-title label-text font-medium"
					>
						{m.char_form_example_dialogues_heading()}{exampleDialogues.length
							? m.char_form_count_suffix({ count: String(exampleDialogues.length) })
							: ""}{m.char_form_tokens_suffix({ count: String(tokens.current?.example_dialogues ?? 0) })}
					</div>
					<div class="collapse-content">
						<div class="form-control gap-2">
							<div
								class="flex items-center justify-between"
							>
								<span
									class="label-text"
									>{m.char_form_example_dialogues_label()}
									{"{{char}}"}
									{m.char_form_example_dialogues_talks()}</span
								>
								<div class="flex items-center gap-2">
									<GenerateFieldButton
										field="example_dialogues"
										getContext={fieldContext}
										onresult={(text) => exampleDialogues.push(text)}
									/>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										onclick={addExampleDialogue}
									>
										{m.char_form_add_example()}
									</button>
								</div>
							</div>
							{#each exampleDialogues as _, i}
								<div
									class="flex gap-2"
								>
									<textarea
										class="textarea textarea-bordered field-sizing-content min-h-24 w-full"
										bind:value={
											exampleDialogues[
												i
											]
										}
										placeholder={"{{user}}: What are you doing here?\n{{char}}: *glances over* Waiting for you, obviously."}

									></textarea>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										aria-label={m.char_form_remove_example_dialogue()}
										onclick={() =>
											removeExampleDialogue(
												i,
											)}
									>
										✕
									</button>
								</div>
							{/each}
						</div>
					</div>
				</div>

				<div
					class="collapse-arrow bg-base-200 border-base-300 join-item collapse border"
				>
					<input type="checkbox" />
					<div
						class="collapse-title label-text font-medium"
					>
						{m.char_form_system_prompt_heading()}{m.char_form_tokens_suffix({ count: String(tokens.current?.system_prompt ?? 0) })}
					</div>
					<div
						class="collapse-content flex flex-col gap-2"
					>
						<p class="text-sm opacity-70">
							{m.char_form_system_prompt_body()}
						</p>
						<p
							class="whitespace-pre-wrap rounded-box bg-base-300 p-2 text-xs opacity-60"
						>
							{defaults.systemPrompt}
						</p>
						<textarea
							class="textarea textarea-bordered field-sizing-content min-h-32 w-full"
							bind:value={
								systemPrompt
							}
							placeholder={m.char_form_system_prompt_placeholder()}
						></textarea>
					</div>
				</div>
			</div>
		</div>
	</div>

	<div class="flex items-center gap-4">
		<button class="btn btn-primary" type="submit" disabled={saving}>
			{saving ? m.char_form_saving() : submitLabel}
		</button>
		<button class="btn btn-ghost" type="button" disabled={saving} onclick={cancel}>
			{m.char_form_cancel()}
		</button>
		<span class="text-sm opacity-70">{m.char_form_total_tokens({ count: String(tokens.current?.total ?? 0) })}</span>
		{#if error}
			<p class="text-error text-sm">{error}</p>
		{/if}
	</div>
</form>

<ConfirmDialog
	open={pendingNavigationUrl !== null}
	title={m.char_form_unsaved_changes_title()}
	message={m.char_form_unsaved_changes_confirm()}
	confirmLabel={m.char_form_unsaved_changes_leave()}
	danger
	onconfirm={confirmNavigation}
	oncancel={() => (pendingNavigationUrl = null)}
/>
