import { expect, it } from 'vitest';
import cases from '../../../../core/tags/testdata/split.json';
import { splitTags } from './tags';

it('splits tags the way the core does', () => {
	for (const { text, tags } of cases) expect(splitTags(text)).toEqual(tags);
});
