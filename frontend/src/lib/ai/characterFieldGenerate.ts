import { runAlongside } from '$lib/storage';

export type GeneratableField =
	| 'tags'
	| 'description'
	| 'personality'
	| 'scenario'
	| 'first_message'
	| 'alternate_greetings'
	| 'example_dialogues';

/** What's filled in so far, which the generated text should fit. */
export interface CharacterFieldContext {
	name: string;
	tags: string[];
	description: string;
	personality: string;
	scenario: string;
	first_message: string;
	alternate_greetings: string[];
	example_dialogues: string[];
}

/** Writes one field of a character. The caller decides whether to replace the
 *  field or add to it. Tags are separated by commas. */
export function generateCharacterField(
	field: GeneratableField,
	card: CharacterFieldContext,
	instructions = ''
): Promise<string> {
	return runAlongside('ai.field', { field, card, instructions });
}
