import defaults from '$lib/core/gen/defaults.json';

/** ISO 639-1 codes and names, from core/languages. */
export const LANGUAGES: [code: string, name: string][] = defaults.languages.map(({ code, name }) => [code, name]);

export function languageName(code: string): string {
	return LANGUAGES.find(([c]) => c === code)?.[1] ?? code;
}
