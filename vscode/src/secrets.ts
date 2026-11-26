/**
 * Thin wrapper around VS Code's SecretStorage API.
 *
 * Secrets live on-disk encrypted per-machine and are NOT synced via Settings
 * Sync — which is exactly what we want for the Orchid Cloud API key: one key
 * shared across devices, but each device has its own local copy rather than
 * Microsoft syncing the secret through their cloud.
 */

import * as vscode from 'vscode';

const CLOUD_API_KEY = 'orchid.cloudApiKey';

let storage: vscode.SecretStorage | null = null;

export function initSecrets(context: vscode.ExtensionContext): void {
  storage = context.secrets;
}

function requireStorage(): vscode.SecretStorage {
  if (!storage) throw new Error('initSecrets(context) must be called during activate()');
  return storage;
}

export async function getCloudApiKey(): Promise<string> {
  const v = await requireStorage().get(CLOUD_API_KEY);
  return v ?? '';
}

export async function setCloudApiKey(key: string): Promise<void> {
  await requireStorage().store(CLOUD_API_KEY, key);
}

export async function clearCloudApiKey(): Promise<void> {
  await requireStorage().delete(CLOUD_API_KEY);
}
