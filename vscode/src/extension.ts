import * as vscode from 'vscode';
import { startOrchidBackend, stopOrchidBackend } from './orchid-backend';
import { applyCloudEnv, startOrchidCloud, stopOrchidCloud } from './orchid-cloud';
import { initSecrets } from './secrets';
import { OrchidApiClient, Agent } from './api-client';
import { NotificationManager } from './notifications';
import { openAgentConfig } from './agent-config-panel';
import { OrchidSidebar } from './sidebar';
import { registerSetupCommands } from './setup';
import { SupervisedSession, DEFAULT_BYPASS_TOOLS } from './types';

interface SavedConfig {
  customName?: string;
  bypassTools: string[];
  bashCategories?: string[];
}

// Active supervision (NOT persisted — cleared on restart)
let supervised = new Map<string, SupervisedSession>();
// Saved configs by agent name (persisted across restarts)
// Keyed by agent name (not conversation_file) so configs survive new conversations
let savedConfigs = new Map<string, SavedConfig>();
let apiClient: OrchidApiClient;
let notifications: NotificationManager;
let statusBarItem: vscode.StatusBarItem;
let sidebar: OrchidSidebar;
let extensionContext: vscode.ExtensionContext;
let outputChannel: vscode.OutputChannel;

function log(msg: string): void {
  const ts = new Date().toISOString().substring(11, 19);
  const line = `[${ts}] ${msg}`;

  // Write to Output Channel
  if (outputChannel) outputChannel.appendLine(line);

  // Also write to file for easy inspection
  try {
    const fs = require('fs');
    const path = require('path');
    const os = require('os');
    const dir = path.join(os.homedir(), '.orchid');
    if (!fs.existsSync(dir)) fs.mkdirSync(dir, { recursive: true });
    fs.appendFileSync(path.join(dir, 'extension.log'), line + '\n');
  } catch {}
}

// ── Activation ──

export async function activate(context: vscode.ExtensionContext) {
  const config = vscode.workspace.getConfiguration('orchid');
  if (!config.get<boolean>('enabled', true)) {
    return;
  }

  extensionContext = context;
  outputChannel = vscode.window.createOutputChannel('Orchid');
  context.subscriptions.push(outputChannel);
  log('Orchid extension activating');

  // Supervised state is NOT persisted — user explicitly turns supervision on each launch.
  supervised = new Map();

  // Saved configs ARE persisted — name/bypass survive restarts per agent name.
  const savedConfigsArr = context.globalState.get<[string, SavedConfig][]>('savedConfigs', []);
  savedConfigs = new Map(savedConfigsArr);

  // SecretStorage must be initialized before any module that reads/writes cloud key
  initSecrets(context);

  // Wire cloud env before Python spawns so the backend inherits ORCHID_CLOUD_URL etc.
  const cloudEnv = await applyCloudEnv();

  // Start Python backend
  await startOrchidBackend();

  // In local-spawn mode this also starts a cloud process locally; otherwise no-op
  startOrchidCloud().catch(() => { /* errors already logged to Orchid Cloud output channel */ });

  // First-run fallback: remote mode with no key → prompt user to configure
  if (cloudEnv.needsKey) {
    vscode.window.showWarningMessage(
      'Orchid Cloud is enabled but no API key is set. Configure it to get mobile notifications + LLM-assisted classification.',
      'Configure now', 'Later',
    ).then((choice) => {
      if (choice === 'Configure now') {
        vscode.commands.executeCommand('orchid.setCloudApiKey');
      }
    });
  }

  // Create API client + WebSocket
  apiClient = new OrchidApiClient();
  apiClient.connectWebSocket();

  // Create notification manager
  notifications = new NotificationManager(apiClient, supervised);

  // Unified sidebar webview (toolbar + toggle + search + list)
  sidebar = new OrchidSidebar(
    apiClient,
    () => supervised,
    (agent) => configureAgentFromSidebar(agent),
    () => stopAllCommand(),
  );
  context.subscriptions.push(
    vscode.window.registerWebviewViewProvider('orchid.sidebar', sidebar),
  );

  // Status bar
  statusBarItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 50);
  statusBarItem.command = 'orchid.sidebar.focus';
  updateStatusBar();
  statusBarItem.show();
  context.subscriptions.push(statusBarItem);

  apiClient.on('event', () => updateStatusBar());
  apiClient.on('connectionChange', () => updateStatusBar());

  // Commands
  context.subscriptions.push(
    vscode.commands.registerCommand('orchid.refreshAgents', () => sidebar.refresh()),
    vscode.commands.registerCommand('orchid.superviseSession', () => superviseSessionCommand()),
    vscode.commands.registerCommand('orchid.stopSupervising', () => stopSupervisingCommand()),
    vscode.commands.registerCommand('orchid.stopAll', () => stopAllCommand()),
    vscode.commands.registerCommand('orchid.stopAgentSession', () => stopAgentSessionCommand()),
  );

  // Setup / uninstall commands
  registerSetupCommands(context);

  // First-run check: if engine path not set, prompt user to run Setup
  const hasEnginePath = !!vscode.workspace.getConfiguration('orchid').get<string>('enginePath', '');
  if (!hasEnginePath) {
    vscode.window.showInformationMessage(
      'Welcome to Orchid! Run "Orchid: Setup" to complete installation.',
      'Run Setup'
    ).then(choice => {
      if (choice === 'Run Setup') {
        vscode.commands.executeCommand('orchid.setup');
      }
    });
  }

  // Initial sync to backend
  syncSupervisedToBackend();
}

export async function deactivate() {
  notifications?.dispose();
  apiClient?.disconnectWebSocket();
  await stopOrchidCloud();
  await stopOrchidBackend();
}

// ── Sync supervised state to backend ──

function syncSupervisedToBackend(): void {
  const http = require('http');
  const port = vscode.workspace.getConfiguration('orchid').get<number>('port', 8420);

  const sessions: Record<string, any> = {};
  for (const [file, info] of supervised.entries()) {
    sessions[info.agentName] = {
      agentName: info.agentName,
      customName: info.customName,
      conversationFile: file,
      bypassTools: info.bypassTools,
      bashCategories: (info as any).bashCategories || [],
    };
  }

  const body = JSON.stringify({ sessions });
  const req = http.request({
    hostname: '127.0.0.1', port,
    path: '/hooks/supervised-sessions',
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
  }, () => {});
  req.on('error', () => {});
  req.write(body);
  req.end();
}

function refreshAll(): void {
  syncSupervisedToBackend();
  updateStatusBar();
  sidebar?.refresh();
}

async function configureAgentFromSidebar(agent: Agent): Promise<void> {
  log(`configureAgent: opening for agent=${agent.name} file=${agent.conversation_file}`);

  const current = supervised.get(agent.conversation_file) || null;
  const fallbackConfig = savedConfigs.get(agent.conversation_file);
  const configToShow: any = current || (fallbackConfig ? {
    agentName: agent.name,
    customName: fallbackConfig.customName,
    conversationFile: agent.conversation_file,
    bypassTools: fallbackConfig.bypassTools,
    bashCategories: fallbackConfig.bashCategories,
  } : null);

  const result = await openAgentConfig(agent, configToShow);
  if (!result) return;

  savedConfigs.set(agent.conversation_file, {
    customName: result.customName || undefined,
    bypassTools: result.bypassTools,
    bashCategories: result.bashCategories,
  });
  extensionContext.globalState.update('savedConfigs', Array.from(savedConfigs.entries()));

  if (result.supervised) {
    supervised.set(agent.conversation_file, {
      agentName: agent.name,
      customName: result.customName || undefined,
      conversationFile: agent.conversation_file,
      bypassTools: result.bypassTools,
      bashCategories: result.bashCategories,
    });
    vscode.window.showInformationMessage(`Orchid: Supervising ${result.customName || agent.name}`);
  } else {
    supervised.delete(agent.conversation_file);
    vscode.window.showInformationMessage(`Orchid: Stopped supervising ${result.customName || agent.name} (config saved)`);
  }

  refreshAll();
}

// ── Status Bar ──

async function updateStatusBar() {
  const count = supervised.size;
  const isConnected = apiClient?.isConnected();
  log(`updateStatusBar: supervised=${count} connected=${isConnected}`);

  if (!isConnected) {
    statusBarItem.text = '$(circle-slash) Orchid: Offline';
    statusBarItem.backgroundColor = new vscode.ThemeColor('statusBarItem.errorBackground');
    return;
  }

  if (count === 0) {
    statusBarItem.text = '🌸 Orchid: Off';
    statusBarItem.backgroundColor = undefined;
    return;
  }

  statusBarItem.text = `🌸 Orchid: ${count} supervised`;
  statusBarItem.backgroundColor = undefined;
}

// ── Commands ──

async function superviseSessionCommand() {
  // Legacy quick-pick flow — kept for command palette compatibility
  const agents = await apiClient.getAgents();
  const now = Date.now();
  const recent = agents.filter((a: Agent) => {
    if (!a.last_active) return false;
    return now - new Date(a.last_active).getTime() < 10 * 60 * 1000;
  });

  if (!recent.length) {
    vscode.window.showInformationMessage('Orchid: No active sessions. Use the Orchid sidebar to configure agents once they appear.');
    return;
  }

  const items = recent.map((a: Agent) => {
    const existing = supervised.get(a.conversation_file);
    return {
      label: existing?.customName || a.name,
      description: existing ? 'supervising' : 'not supervised',
      detail: a.conversation_file,
      agent: a,
    };
  });

  const picked = await vscode.window.showQuickPick(items, { placeHolder: 'Select agent to configure' });
  if (!picked) return;

  await configureAgentFromSidebar(picked.agent);
}

async function stopSupervisingCommand() {
  if (supervised.size === 0) {
    vscode.window.showInformationMessage('Orchid: No sessions being supervised');
    return;
  }

  const items = Array.from(supervised.values()).map(s => ({
    label: s.customName || s.agentName,
    detail: s.conversationFile,
  }));

  const picked = await vscode.window.showQuickPick(items, {
    placeHolder: 'Stop supervising which session?',
    canPickMany: true,
  });

  if (picked) {
    for (const p of picked) {
      supervised.delete(p.detail!);
    }
    refreshAll();
    vscode.window.showInformationMessage(`Orchid: Stopped supervising ${picked.length} session(s)`);
  }
}

async function stopAllCommand() {
  if (supervised.size === 0) {
    vscode.window.showInformationMessage('Orchid: No sessions being supervised');
    return;
  }

  const confirm = await vscode.window.showWarningMessage(
    `Stop supervising all ${supervised.size} sessions?`,
    'Stop All', 'Cancel'
  );
  if (confirm !== 'Stop All') return;

  const count = supervised.size;
  supervised.clear();
  refreshAll();
  log(`stopAll: cleared ${count} supervised sessions`);
  vscode.window.showInformationMessage(`Orchid: Stopped all supervision (${count} sessions)`);
}

async function stopAgentSessionCommand() {
  if (supervised.size === 0) {
    vscode.window.showInformationMessage('Orchid: No supervised sessions to stop');
    return;
  }

  const items = Array.from(supervised.values()).map(s => ({
    label: s.customName || s.agentName,
    detail: s.conversationFile,
    agentName: s.agentName,
  }));

  let target: typeof items[0];
  if (items.length === 1) {
    target = items[0];
  } else {
    const picked = await vscode.window.showQuickPick(items, { placeHolder: 'Stop which agent session?' });
    if (!picked) return;
    target = picked;
  }

  const confirm = await vscode.window.showWarningMessage(
    `Stop session "${target.label}"? Claude will end its turn on the next tool call.`,
    { modal: true },
    'Stop session',
  );
  if (confirm !== 'Stop session') return;

  const http = require('http');
  const port = vscode.workspace.getConfiguration('orchid').get<number>('port', 8420);
  const uuid = target.detail?.replace(/\\/g, '/').split('/').pop()?.replace('.jsonl', '') || '';
  const body = JSON.stringify({ session_id: uuid, agent_name: target.agentName });

  await new Promise<void>((resolve) => {
    const req = http.request({
      hostname: '127.0.0.1', port,
      path: '/hooks/stop-session',
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
    }, (res: any) => { res.resume(); res.on('end', () => resolve()); });
    req.on('error', () => resolve());
    req.setTimeout(5000, () => { req.destroy(); resolve(); });
    req.write(body);
    req.end();
  });

  vscode.window.showInformationMessage(`Orchid: Stop delivered to ${target.label}. Will wind down on next tool call.`);
}
