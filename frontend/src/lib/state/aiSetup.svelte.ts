/** Guides people to an AI that writes the replies. What it does goes on while
 *  the dialog (see AiSetupDialog.svelte) is closed. */
import { describeAiError, describeFailedCheck, type AiProblem, type FailedCheck } from '$lib/ai/errors';
import { dismissNotification, notify } from '$lib/state/notifications.svelte';
import { getPreferences, reloadPreferences, switchProvider, updatePreferences, updateProviderConfig } from '$lib/state/preferences.svelte';
import { keepPage, run, runAlongside, watch } from '$lib/storage';
import type { ProviderConfig } from '$lib/types';
import { isWailsDesktop } from '$lib/wails';
import { m } from '$lib/paraglide/messages.js';

/** What runs AI on this device, see EngineStatus in core/ai/engine.go. */
export interface Engine {
	provider: 'ollama' | 'browser';
	state: 'ready' | 'stopped' | 'missing' | 'unsupported';
	size: number;
	slow: boolean;
	erasable: boolean;
}

interface Models {
	installed: string[];
	/** The first one writes best, the others are smaller and smaller. */
	recommended: { name: string; size: number }[];
}

export type Step = 'where' | 'have' | 'address' | 'install' | 'model' | 'online' | 'done';

/** What is being done right now. */
export interface Job {
	kind: 'engine' | 'model' | 'other';
	/** In bytes, null until it's known. */
	progress: { done: number; total: number } | null;
	controller: AbortController;
}

/** Where models are downloaded to and run. */
interface Target {
	provider: 'ollama' | 'browser';
	baseUrl: string;
}

const LOCAL_OLLAMA = 'http://localhost:11434';

let isOpen = $state(false);
let steps = $state<Step[]>(['where']);
let engine = $state.raw<Engine | null>(null);
let target = $state.raw<Target>({ provider: 'ollama', baseUrl: LOCAL_OLLAMA });
let models = $state.raw<Models>({ installed: [], recommended: [] });
let job = $state<Job | null>(null);
let problem = $state.raw<AiProblem | null>(null);
let needed = $state(false);
let latestCheck = 0;
let notification = '';

export const isAiSetupOpen = (): boolean => isOpen;
export const getSetupStep = (): Step => steps[steps.length - 1];
export const canGoBack = (): boolean => steps.length > 1 && getSetupStep() !== 'done';
export const getEngine = (): Engine | null => engine;
/** Whether the chosen way takes long to write replies. */
export const isSlow = (): boolean => target.provider === 'browser' && (engine?.slow ?? false);
export const getInstalledModels = (): string[] => models.installed;
export const getSetupJob = (): Job | null => job;
export const getSetupProblem = (): AiProblem | null => problem;
/** Whether the user has yet to choose an AI, as far as that is known. */
export const isAiNeeded = (): boolean => needed;

export function openAiSetup(): void {
	dismissNotification(notification);
	isOpen = true;
}

export function closeAiSetup(): void {
	isOpen = false;
	if (job) return;
	steps = ['where'];
	problem = null;
}

export function goTo(step: Step): void {
	problem = null;
	steps = [...steps, step];
}

export function goBack(): void {
	problem = null;
	steps = steps.slice(0, -1);
}

export async function checkAiNeeded(): Promise<void> {
	const id = ++latestCheck;
	try {
		const answer = await runAlongside<boolean>('ai.needsSetup', null);
		if (id !== latestCheck) return;
		needed = answer;
		// The core may have noted that it found one.
		if (!needed && !getPreferences().aiConfigured) await reloadPreferences();
	} catch (error) {
		console.error(error);
	}
}

export async function loadEngine(): Promise<Engine | null> {
	return (engine = await runAlongside<Engine | null>('ai.engine', null));
}

/** Does one thing at a time. Returns whether it worked. */
async function work(kind: Job['kind'], describe: (error: unknown) => AiProblem, action: (job: Job) => Promise<void>): Promise<boolean> {
	if (job) return false;
	problem = null;
	job = { kind, progress: null, controller: new AbortController() };
	const current = job;
	try {
		await (kind === 'other' || isWailsDesktop() ? action(current) : keepPage(action(current)));
		return true;
	} catch (error) {
		if (!current.controller.signal.aborted) problem = describe(error);
		return false;
	} finally {
		job = null;
	}
}

export const stopSetupJob = (): void => job?.controller.abort();

const explain = (error: unknown): AiProblem => ({
	message: m.ai_setup_failed(),
	details: error instanceof Error ? error.message : String(error),
	settings: false
});

const progressOf = (job: Job) => ({
	signal: job.controller.signal,
	onEvent: (progress: { done: number; total: number }) => void (job.progress = progress)
});

/** Tells the user about something that has finished while the dialog was
 *  closed. */
function announce(message: string, kind: 'success' | 'error', label: string): void {
	if (isOpen) return;
	dismissNotification(notification);
	notification = notify(message, { kind, duration: 0, action: { label, onClick: openAiSetup } });
}

/** For people who don't have Ollama, or don't know. */
export async function setUpLocally(): Promise<void> {
	await work('other', explain, async () => {
		const found = await loadEngine();
		target = { provider: found?.provider ?? 'ollama', baseUrl: LOCAL_OLLAMA };
		if (!found || found.state === 'missing' || found.state === 'unsupported') {
			if (getSetupStep() !== 'install') goTo('install');
			return;
		}
		await showModels(found);
	});
}

/** Starts what runs the models if needed, and lists the ones it has. */
async function showModels(found: Engine): Promise<void> {
	if (found.state === 'stopped') await runAlongside('ai.startEngine', null);
	models = await runAlongside<Models>('ai.models', target);
	// There's nothing to go back to once it's installed.
	if (getSetupStep() === 'install') goBack();
	goTo('model');
}

export async function installEngine(): Promise<void> {
	const done = await work('engine', explain, async (job) => {
		await watch('ai.installEngine', null, progressOf(job));
		const found = await loadEngine();
		if (found) await showModels(found);
	});
	if (done) announce(m.ai_setup_engine_ready(), 'success', m.ai_setup_continue());
	else if (problem) announce(m.ai_setup_failed(), 'error', m.ai_setup_show());
}

/** For people who have Ollama running somewhere. */
export async function connectToOllama(address: string): Promise<void> {
	const baseUrl = address.trim();
	const provider = { ...getPreferences().providerConfigs.ollama, baseUrl };
	await work(
		'other',
		(error) => describeAiError(error, provider),
		async ({ controller }) => {
			models = await runAlongside<Models>('ai.models', provider, { signal: controller.signal });
			target = { provider: 'ollama', baseUrl };
			goTo('model');
		}
	);
}

/** The models to offer: recommended ones, and what else is there already. */
export function getModelChoices(): { name: string; size: number | null; best: boolean | null }[] {
	const { installed, recommended } = models;
	const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();
	const has = (name: string) => installed.some((other) => same(other, name));
	return [
		...recommended.map(({ name, size }, i) => ({ name, size: has(name) ? null : size, best: i === 0 })),
		...installed
			.filter((name) => !recommended.some((other) => same(other.name, name)))
			.map((name) => ({ name, size: null, best: null }))
	];
}

/** Which of them most people are best served with. */
export function getSuggestedModel(): string {
	const choices = getModelChoices();
	const present = choices.find(({ size, name }) => size === null && !/embed/i.test(name));
	const weak = target.provider === 'browser' && (engine?.slow || matchMedia('(pointer: coarse)').matches);
	return (present ?? choices[weak ? models.recommended.length - 1 : 0])?.name ?? '';
}

/** Downloads a model if it isn't there, and uses it from then on. */
export async function chooseModel(name: string, download: boolean): Promise<void> {
	const { provider, baseUrl } = target;
	const done = await work(download ? 'model' : 'other', explain, async (job) => {
		if (download) {
			// Browsers may otherwise delete it when space gets low.
			if (provider === 'browser') void navigator.storage?.persist?.();
			await watch('ai.downloadModel', { provider, baseUrl, model: name }, progressOf(job));
		}
		await use(provider, provider === 'ollama' ? { baseUrl, model: name } : { model: name });
	});
	if (!download) return;
	if (done) announce(m.ai_setup_done(), 'success', m.ai_setup_show());
	else if (problem) announce(m.ai_setup_failed(), 'error', m.ai_setup_show());
}

export async function connectToOpenRouter(apiKey: string): Promise<void> {
	const provider = { ...getPreferences().providerConfigs.openrouter, apiKey: apiKey.trim(), tosAgreed: true };
	await work(
		'other',
		(error) => describeAiError(error, provider),
		async ({ controller }) => {
			const failed = await runAlongside<FailedCheck | null>('ai.check', provider, { signal: controller.signal });
			if (failed) problem = describeFailedCheck(failed, provider);
			else await use('openrouter', { apiKey: provider.apiKey, tosAgreed: true });
		}
	);
}

async function use(provider: ProviderConfig['provider'], settings: Partial<ProviderConfig>): Promise<void> {
	await switchProvider(provider);
	await updateProviderConfig(settings);
	await updatePreferences({ aiConfigured: true });
	latestCheck++; // what is still being checked is outdated
	needed = false;
	goTo('done');
}

/** Deletes what was downloaded to run AI on this device. */
export async function eraseEngine(): Promise<void> {
	await run('ai.eraseEngine');
	if (['ollama', 'browser'].includes(getPreferences().provider.provider)) await updatePreferences({ aiConfigured: false });
	await Promise.all([loadEngine(), checkAiNeeded()]);
}

/** Sizes as shops and app stores show them. */
export function formatSize(bytes: number): string {
	return bytes >= 1e9 ? `${(bytes / 1e9).toFixed(1)} GB` : `${Math.round(bytes / 1e6)} MB`;
}

/** The part of a model's name that tells people something. */
export function shortName(name: string): string {
	return name.replace(/^(?:hf\.co|huggingface\.co)\/[^/]+\//, '').replace(/-GGUF(?=:|$)/i, '').replace(/:(?:latest|Q\d\w*)$/i, '');
}
