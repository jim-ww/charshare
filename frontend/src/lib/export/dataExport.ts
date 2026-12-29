import { reloadAccount } from '$lib/state/auth.svelte';
import { reloadCharacters } from '$lib/state/characters.svelte';
import { reloadSavedCharacters } from '$lib/state/savedCharacters.svelte';
import { reloadPersonas } from '$lib/state/personas.svelte';
import { reloadChats } from '$lib/state/chats.svelte';
import { reloadPreferences } from '$lib/state/preferences.svelte';
import { confirmDialogWithExtra } from '$lib/state/confirmDialog.svelte';
import { base64ToBytes, bytesToBase64 } from '$lib/base64';
import { dismissBackupNotice } from '$lib/state/backupNotice';
import { downloadFile } from '$lib/export/download';
import { run, runAlongside } from '$lib/storage';
import { callCore } from '$lib/core';
import type { PubKey } from '$lib/types';
import { m } from '$lib/paraglide/messages.js';

/** Backups are made and read by the Go core (see core/backup). */
export type DataCategory = 'account' | 'characters' | 'savedCharacters' | 'personas' | 'chats' | 'preferences';

/** Fixed id order — labels/descriptions are locale-dependent (see
 *  dataCategories()) but the set/order of ids themselves is not. */
export const CATEGORY_IDS: DataCategory[] = [
	'account',
	'characters',
	'savedCharacters',
	'personas',
	'chats',
	'preferences'
];

export function dataCategories(): { id: DataCategory; label: string; description: string }[] {
	return [
		{ id: 'account', label: m.data_category_account_label(), description: m.data_category_account_description() },
		{
			id: 'characters',
			label: m.data_category_characters_label(),
			description: m.data_category_characters_description()
		},
		{
			id: 'savedCharacters',
			label: m.data_category_savedCharacters_label(),
			description: m.data_category_savedCharacters_description()
		},
		{ id: 'personas', label: m.data_category_personas_label(), description: m.data_category_personas_description() },
		{ id: 'chats', label: m.data_category_chats_label(), description: m.data_category_chats_description() },
		{
			id: 'preferences',
			label: m.data_category_preferences_label(),
			description: m.data_category_preferences_description()
		}
	];
}

interface BackupFile {
	name: string;
	/** base64 */
	data: string;
}

/** Saves the categories as a JSON file, or a ZIP if there's more than one.
 *  Returns false if the user canceled. */
export async function exportData(categories: DataCategory[]): Promise<boolean> {
	const { name, data } = await run<BackupFile>('backup.export', categories);
	const saved = await downloadFile(base64ToBytes(data), name);
	if (saved && categories.includes('account')) dismissBackupNotice();
	return saved;
}

interface Item {
	category: DataCategory;
	id: string;
	name: string;
}

/** The numbers are zero for the account and preferences. */
export interface ImportSummary {
	category: DataCategory;
	added: number;
	updated: number;
	skipped: number;
}

/** Returns the conflicting items that the user wants to replace. */
async function chooseReplaced(conflicts: Item[]): Promise<Item[]> {
	const chosen: Item[] = [];
	for (const [i, item] of conflicts.entries()) {
		const { name } = item;
		const answer = await confirmDialogWithExtra({
			title: m.import_conflict_title(),
			message:
				item.category === 'chats'
					? m.chats_restore_conflict_message({ name })
					: item.category === 'personas'
						? m.personas_restore_conflict_message({ name })
						: m.characters_restore_conflict_message({ name }),
			confirmLabel: m.import_conflict_replace(),
			extraLabel: m.import_conflict_replace_all()
		});
		if (answer === 'extra') return [...chosen, ...conflicts.slice(i)];
		if (answer === 'confirm') chosen.push(item);
	}
	return chosen;
}

/** What a file has of a category. */
export interface BackupContents {
	category: DataCategory;
	/** 0 for the account and preferences. */
	count: number;
	/** Of the account. */
	publicKey?: PubKey;
	username?: string;
}

async function readBackup(file: File): Promise<BackupFile> {
	return { name: file.name, data: bytesToBase64(new Uint8Array(await file.arrayBuffer())) };
}

export async function inspectDataFile(file: File): Promise<BackupContents[]> {
	return (await callCore<BackupContents[] | null>('backup.inspect', await readBackup(file))) ?? [];
}

/** Imports an exported file, or only some categories of it, asking about items that differ from what's here. */
export async function importDataFile(file: File, only: DataCategory[] | null = null): Promise<ImportSummary[]> {
	type Summary = ImportSummary & { conflicts: Item[] };
	const backup = { ...(await readBackup(file)), only };
	try {
		const summaries = await runAlongside<Summary[]>('backup.import', backup);
		const conflicts = summaries.flatMap((summary) => summary.conflicts);
		const replace = await chooseReplaced(conflicts);
		const replaced = replace.length > 0 ? await runAlongside<Summary[]>('backup.import', { ...backup, replace }) : [];
		return summaries.map(({ category, added, updated, skipped, conflicts }) => {
			const changed = replaced.find((summary) => summary.category === category)?.updated ?? 0;
			return { category, added, updated: updated + changed, skipped: skipped + conflicts.length - changed };
		});
	} finally {
		// Some may have been imported even if others failed.
		await Promise.all([reloadPreferences(), reloadAccount(), reloadCharacters(), reloadSavedCharacters(), reloadPersonas(), reloadChats()]);
	}
}
