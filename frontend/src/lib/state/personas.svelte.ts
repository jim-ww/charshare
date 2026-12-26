import { browser } from '$app/environment';
import type { CharacterId, Persona, PersonaId } from '$lib/types';
import { run, save } from '$lib/storage';
import { confirmDialogWithExtra } from '$lib/state/confirmDialog.svelte';
import type { ImportConflictState } from '$lib/export/importConflict';
import { m } from '$lib/paraglide/messages.js';
import { getMyProfile } from './profile.svelte';
import { getPreferences, updatePreferences } from './preferences.svelte';

/** Personas are local-only, never published. The Go core owns them (see
 *  core/data/personas.go); this is a copy for the UI to show. */
let personas = $state<Record<PersonaId, Persona>>({});
let ready = $state(false);
let initPromise: Promise<void> | null = null;

export function getPersonas(): Persona[] {
	return Object.values(personas);
}

export function getPersona(id: PersonaId): Persona | undefined {
	return personas[id];
}

export function isPersonasReady(): boolean {
	return ready;
}

/** The name to actually show for a persona — while `auto_name` is true (the
 *  always-present initial persona, untouched by the user) this tracks the
 *  profile username live instead of the stored `name`. Falls back to "User"
 *  if that would otherwise be blank, same as the profile username. */
export function personaDisplayName(persona: Persona): string {
	if (persona.auto_name) {
		return getMyProfile()?.username?.trim() || 'User';
	}
	return persona.name.trim() || 'User';
}

async function reload(): Promise<void> {
	personas = Object.fromEntries((await run<Persona[]>('personas.list')).map((persona) => [persona.id, persona]));
}

export function initPersonas(): Promise<void> {
	if (!browser) return Promise.resolve();
	initPromise ??= reload().then(() => {
		ready = true;
	});
	return initPromise;
}

async function change(operation: string, input: unknown): Promise<Persona> {
	const persona = await save<Persona>(`personas.${operation}`, input);
	personas = { ...personas, [persona.id]: persona };
	return persona;
}

export function createPersona(fields: { name: string; description?: string }): Promise<Persona> {
	return change('create', fields);
}

export async function updatePersona(
	id: PersonaId,
	fields: { name: string; description?: string }
): Promise<void> {
	await change('update', { id, description: personas[id]?.description, ...fields });
}

/** Refuses to delete the last persona. */
export async function deletePersona(id: PersonaId): Promise<void> {
	await run('personas.delete', id);
	const { [id]: _removed, ...rest } = personas;
	personas = rest;
}

/** Restores a persona from a data backup under its original id, asking the
 *  user if a different persona with that id exists. */
export async function restorePersona(
	persona: Persona,
	options: { conflict?: ImportConflictState } = {}
): Promise<'added' | 'updated' | 'skipped'> {
	type Result = 'added' | 'updated' | 'skipped' | 'conflict';
	const restore = (replace: boolean) => run<Result>('personas.restore', { item: persona, replace });
	let result = await restore(options.conflict?.replaceAll ?? false);
	if (result === 'conflict') {
		const choice = await confirmDialogWithExtra({
			title: m.import_conflict_title(),
			message: m.personas_restore_conflict_message({ name: personaDisplayName(personas[persona.id] ?? persona) }),
			confirmLabel: m.import_conflict_replace(),
			extraLabel: m.import_conflict_replace_all()
		});
		if (choice === 'cancel') return 'skipped';
		if (choice === 'extra' && options.conflict) options.conflict.replaceAll = true;
		result = await restore(true);
	}
	if (result === 'conflict') return 'skipped';
	if (result !== 'skipped') await reload();
	return result;
}

export function exportPersona(id: PersonaId): Promise<string> {
	return run('personas.export', id);
}

/** Reads an exported persona, for the caller to pass to createPersona. */
export function importPersonaDraft(json: string): Promise<{ name: string; description: string }> {
	return run('personas.parse', json);
}

/** Which persona is currently selected for `characterId`, falling back to
 *  whichever persona happens to be first if none was ever picked (or the
 *  previously-picked one was deleted). */
export function getSelectedPersonaId(characterId: CharacterId): PersonaId | undefined {
	const selected = getPreferences().personaSelections[characterId];
	if (selected && personas[selected]) return selected;
	return Object.keys(personas)[0];
}

export async function selectPersonaForCharacter(characterId: CharacterId, personaId: PersonaId): Promise<void> {
	await updatePreferences({
		personaSelections: { ...getPreferences().personaSelections, [characterId]: personaId }
	});
}

export function __setPersonasForTests(next: Record<PersonaId, Persona>): void {
	personas = next;
	ready = true;
	void run('storage.set', { key: 'charshare:personas', value: next });
}
