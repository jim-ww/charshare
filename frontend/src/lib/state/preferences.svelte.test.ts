import { expect, it } from 'vitest';
import cases from '../../../../core/social/testdata/blocked.json';
import { __setPreferencesForTests, isCharacterBlocked } from './preferences.svelte';

it('blocks the same characters as the core', () => {
	__setPreferencesForTests({ blockedAuthors: ['them'], blockedTags: ['horror'] });
	for (const { blocked, ...character } of cases) {
		expect([character, isCharacterBlocked(character, 'me')]).toEqual([character, blocked]);
	}
});
