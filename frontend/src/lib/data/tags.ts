import defaults from '$lib/core/gen/defaults.json';

export type PredefinedTagType =
	| "tone"
	| "identity"
	| "dynamic"
	| "origin"
	| "dere"
	| "role"
	| "species"
	| "setting"
	| "relationship"
	| "pov"
	| "kink"
	| "misc";

export interface PredefinedTag {
	name: string;
	description?: string;
	type: PredefinedTagType;
}

/** Suggested tags, roughly by popularity (see core/tags). */
export const PREDEFINED_TAGS = defaults.tags as PredefinedTag[];

/** The tags in text separated by commas, written the way all tags are (see
 *  core/tags). */
export function splitTags(text: string): string[] {
	const tags = text.split(/[,\n]/).map((tag) => tag.trim().toLowerCase().replace(/\s+/g, '-'));
	return [...new Set(tags)].filter(Boolean);
}
