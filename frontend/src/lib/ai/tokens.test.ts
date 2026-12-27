import { describe, expect, it } from 'vitest';
import { countCharacterTokens, countTokens, formatTokenCount } from './tokens.svelte';

it('counts every entry of a character, in the right fields', async () => {
	const [hello, twoWords] = await countTokens(['Hello', 'Hello there']);
	expect([hello, twoWords]).toEqual([1, 2]);
	expect(
		await countCharacterTokens({
			description: 'Hello',
			personality: '',
			scenario: 'Hello there',
			system_prompt: '',
			first_message: '',
			alternate_greetings: [],
			example_dialogues: ['Hello', 'Hello there']
		})
	).toEqual({
		description: 1,
		personality: 0,
		scenario: 2,
		system_prompt: 0,
		first_message: 0,
		alternate_greetings: 0,
		example_dialogues: 3,
		total: 6
	});
});

describe('formatTokenCount', () => {
	it.each([
		[0, '0'],
		[999, '999'],
		[1000, '1k'],
		[1234, '1.2k'],
		[12500, '12.5k']
	])('shows %i as %s', (count, text) => expect(formatTokenCount(count)).toBe(text));
});
