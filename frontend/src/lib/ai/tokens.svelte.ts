import { callCore } from '$lib/core';
import type { CharacterFields } from '$lib/types/character';

/** Estimates tokens the way OpenAI's models count them. Others differ a bit. */
export function countTokens(texts: string[]): Promise<number[]> {
	return new Promise((resolve, reject) => {
		if (waiting.push({ texts, resolve, reject }) === 1) queueMicrotask(countWaiting);
	});
}

// Calls made together, as by a list of characters, go to the core as one.
let waiting: { texts: string[]; resolve(counts: number[]): void; reject(error: unknown): void }[] = [];

async function countWaiting(): Promise<void> {
	const calls = waiting;
	waiting = [];
	try {
		const counts = await callCore<number[]>('tokens.count', calls.flatMap(({ texts }) => texts));
		for (const { texts, resolve } of calls) resolve(counts.splice(0, texts.length));
	} catch (error) {
		for (const { reject } of calls) reject(error);
	}
}

/** Compact form of a count, such as `1.2k`. */
export function formatTokenCount(n: number): string {
	return n >= 1000 ? `${(n / 1000).toFixed(1).replace(/\.0$/, '')}k` : String(n);
}

const FIELDS = [
	'description',
	'personality',
	'scenario',
	'system_prompt',
	'first_message',
	'alternate_greetings',
	'example_dialogues'
] as const;

type Field = (typeof FIELDS)[number];

/** Lists count every entry. */
export type CharacterTokens = Record<Field | 'total', number>;

export async function countCharacterTokens(character: Pick<CharacterFields, Field>): Promise<CharacterTokens> {
	const texts = FIELDS.flatMap((field) => [character[field]].flat().map((text) => ({ field, text })));
	const counts = await countTokens(texts.map(({ text }) => text));
	const result = Object.fromEntries([...FIELDS, 'total'].map((field) => [field, 0])) as CharacterTokens;
	texts.forEach(({ field }, i) => {
		result[field] += counts[i];
		result.total += counts[i];
	});
	return result;
}

/** Keeps a character's token counts up to date for a component. They are null
 *  until counted for the first time. */
export function characterTokens(get: () => Pick<CharacterFields, Field> | null | undefined): {
	readonly current: CharacterTokens | null;
} {
	let current = $state.raw<CharacterTokens | null>(null);
	$effect(() => {
		const character = get();
		if (!character) {
			current = null;
			return;
		}
		let outdated = false;
		countCharacterTokens(character).then(
			(tokens) => {
				if (!outdated) current = tokens;
			},
			(error) => console.error('Could not count tokens:', error)
		);
		return () => {
			outdated = true;
		};
	});
	return {
		get current() {
			return current;
		}
	};
}
