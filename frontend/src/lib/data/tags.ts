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
