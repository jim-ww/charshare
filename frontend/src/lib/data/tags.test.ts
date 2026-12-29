import { expect, it } from 'vitest';
import { splitTags } from './tags';

it('splits tags at commas', () => {
	expect(splitTags('botanist, Mystery ,cozy,, slice of life, Cozy, ')).toEqual(['botanist', 'mystery', 'cozy', 'slice-of-life']);
	expect(splitTags(' , ')).toEqual([]);
});
