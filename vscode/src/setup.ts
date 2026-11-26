import * as vscode from 'vscode';
import * as fs from 'fs';
import * as path from 'path';
import * as os from 'os';
import * as http from 'http';
import * as https from 'https';
import { execSync } from 'child_process';
import { setCloudApiKey, getCloudApiKey, clearCloudApiKey } from './secrets';

const HOOK_NAMES = [
  // PreToolUse timeout = 10 min so mobile users have real breathing room.
  // Backend fails closed on timeout (deny with "Mobile approval timed out — task paused").
  { name: 'orchid-hook.sh', py: 'orchid_hook.py', event: 'PreToolUse', matcher: '.*', timeout: 600 },
  { name: 'orchid-post-hook.sh', py: 'orchid_post_hook.py', event: 'PostToolUse', matcher: 'Bash|Write|Edit', timeout: 10 },
  { name: 'orchid-notify-hook.sh', py: 'orchid_notify_hook.py', event: 'Notification', matcher: 'permission_prompt|idle_prompt', timeout: 5 },
  { name: 'orchid-stop-hook.sh', py: 'orchid_stop_hook.py', event: 'Stop', matcher: '', timeout: 10 },
  { name: 'orchid-session-hook.sh', py: 'orchid_session_hook.py', event: 'SessionStart', matcher: '', timeout: 5 },
];

function claudeSettingsPath(): string {
  return path.join(os.homedir(), '.claude', 'settings.json');
}

function claudeHooksDir(): string {
  return path.join(os.homedir(), '.claude', 'hooks');
}

async function pickEnginePath(defaultPath: string): Promise<string | null> {
  const example = process.platform === 'win32' ? 'C:/Users/you/orchid' : '/Users/you/orchid';
  const picked = await vscode.window.showInputBox({
    prompt: 'Path to Orchid engine directory (contains engine/orchid/)',
    placeHolder: `e.g., ${example}`,
    value: defaultPath,
    ignoreFocusOut: true,
    validateInput: (val) => {
      if (!val) return 'Required';
      const candidate = path.join(val, 'engine', 'orchid', 'cli.py');
      if (!fs.existsSync(candidate)) {
        return `Not found: ${candidate}`;
      }
      return null;
    },
  });
  return picked || null;
}

function detectSystemPython(): string {
  // Try the common names in order. Returns the first one that responds to --version.
  const candidates = process.platform === 'win32' ? ['python', 'python3'] : ['python3', 'python'];
  for (const cmd of candidates) {
    try {
      execSync(`${cmd} --version`, { timeout: 3000, stdio: 'pipe' });
      return cmd;
    } catch {
      // try next
    }
  }
  return process.platform === 'win32' ? 'python' : 'python3';
}

async function pickPythonPath(defaultPath: string): Promise<string | null> {
  const autoDetected = defaultPath || detectSystemPython();
  const picked = await vscode.window.showInputBox({
    prompt: 'Path to Python executable (or blank to auto-detect)',
    placeHolder: autoDetected,
    value: defaultPath,
    ignoreFocusOut: true,
  });
  if (picked === undefined) return null;
  if (!picked.trim()) return autoDetected;
  return picked.trim();
}

// ── Cloud credential prompts ──

function probeCloud(baseUrl: string, apiKey: string): Promise<{ ok: boolean; error?: string }> {
  return new Promise((resolve) => {
    const lib = baseUrl.startsWith('https:') ? https : http;
    try {
      const url = new URL(baseUrl + '/v1/classify');
      const body = JSON.stringify({ message: 'ping' });
      const req = lib.request(
        {
          hostname: url.hostname,
          port: url.port || (baseUrl.startsWith('https:') ? 443 : 80),
          path: url.pathname,
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'Authorization': `Bearer ${apiKey}`,
            'Content-Length': Buffer.byteLength(body),
          },
        },
        (res) => {
          res.resume();
          if (res.statusCode === 200 || res.statusCode === 502) {
            // 200 = happy path, 502 = cloud is up but Bedrock hiccup (still means auth worked)
            resolve({ ok: true });
          } else if (res.statusCode === 401 || res.statusCode === 403) {
            resolve({ ok: false, error: `API key rejected (${res.statusCode})` });
          } else {
            resolve({ ok: false, error: `Unexpected status ${res.statusCode}` });
          }
        },
      );
      req.on('error', (err) => resolve({ ok: false, error: err.message }));
      req.setTimeout(8000, () => { req.destroy(); resolve({ ok: false, error: 'Timeout' }); });
      req.write(body);
      req.end();
    } catch (err: any) {
      resolve({ ok: false, error: err.message });
    }
  });
}

async function pickCloudApiKey(cloudUrl: string, existing: string): Promise<string | null> {
  const placeholder = existing ? '(leave blank to keep existing)' : 'Paste your cloud API key';
  const input = await vscode.window.showInputBox({
    prompt: `Orchid Cloud API key for ${cloudUrl}`,
    placeHolder: placeholder,
    password: true,
    ignoreFocusOut: true,
    value: '',
  });
  if (input === undefined) return null;       // cancelled
  const trimmed = input.trim();
  if (!trimmed && existing) return existing;  // keep existing
  if (!trimmed) return '';                     // explicitly blank → local-only mode
  return trimmed;
}

async function pickMachineName(defaultName: string): Promise<string | null> {
  const picked = await vscode.window.showInputBox({
    prompt: 'Friendly name for this machine (shown on your phone)',
    placeHolder: defaultName,
    value: defaultName,
    ignoreFocusOut: true,
  });
  if (picked === undefined) return null;
  return picked.trim() || defaultName;
}

async function runSetup(): Promise<void> {
  const out = vscode.window.createOutputChannel('Orchid Setup');
  out.show(true);

  // 1. Ask for engine path
  let enginePath = vscode.workspace.getConfiguration('orchid').get<string>('enginePath', '');
  if (!enginePath) {
    // Try to guess: extension install location's parent
    const extPath = vscode.extensions.getExtension('codetrend.orchid')?.extensionPath || '';
    if (extPath) {
      // Try parent (vscode/) -> parent (orchid/)
      const guess = path.resolve(extPath, '..');
      if (fs.existsSync(path.join(guess, 'engine', 'orchid', 'cli.py'))) {
        enginePath = guess;
      }
    }
  }
  const finalEngine = await pickEnginePath(enginePath);
  if (!finalEngine) {
    out.appendLine('Setup cancelled.');
    return;
  }
  out.appendLine(`Engine path: ${finalEngine}`);

  // 2. Ask for Python path
  let pythonPath = vscode.workspace.getConfiguration('orchid').get<string>('pythonPath', '');
  if (!pythonPath) {
    const venv = path.join(finalEngine, 'engine', 'venv', 'Scripts', 'python.exe');
    if (fs.existsSync(venv)) pythonPath = venv;
    else {
      const venvUnix = path.join(finalEngine, 'engine', 'venv', 'bin', 'python');
      if (fs.existsSync(venvUnix)) pythonPath = venvUnix;
    }
  }
  const finalPython = await pickPythonPath(pythonPath);
  if (!finalPython) {
    out.appendLine('Setup cancelled.');
    return;
  }
  out.appendLine(`Python: ${finalPython}`);

  // 3. Verify Python + install deps
  out.appendLine('Checking Python and installing dependencies...');
  try {
    const pythonCheck = execSync(`"${finalPython}" --version`, { timeout: 5000 }).toString();
    out.appendLine(`  ${pythonCheck.trim()}`);

    // Check if fastapi is installed — if not, offer to pip install
    let needsEngine = false;
    try {
      execSync(`"${finalPython}" -c "import fastapi"`, { timeout: 5000, stdio: 'pipe' });
      out.appendLine('  fastapi already installed ✓');
    } catch {
      needsEngine = true;
    }
    // Cloud deps: boto3 (used by the classifier via Bedrock)
    const cloudReqFile = path.join(finalEngine, 'cloud', 'requirements.txt');
    const hasCloudPkg = fs.existsSync(cloudReqFile);
    let needsCloud = false;
    if (hasCloudPkg) {
      try {
        execSync(`"${finalPython}" -c "import boto3"`, { timeout: 5000, stdio: 'pipe' });
        out.appendLine('  boto3 already installed ✓');
      } catch {
        needsCloud = true;
      }
    }

    if (needsEngine || needsCloud) {
      const parts: string[] = [];
      if (needsEngine) parts.push('engine (fastapi, uvicorn, websockets, pydantic, pydantic-settings, click)');
      if (needsCloud) parts.push('cloud classifier (boto3)');
      const shouldInstall = await vscode.window.showInformationMessage(
        `Orchid needs to install Python dependencies: ${parts.join(' + ')}. Proceed?`,
        'Install',
        'Cancel'
      );
      if (shouldInstall !== 'Install') {
        out.appendLine('Dependency install declined. Setup incomplete.');
        return;
      }
      if (needsEngine) {
        out.appendLine('Installing engine dependencies...');
        const reqFile = path.join(finalEngine, 'engine', 'requirements.txt');
        execSync(`"${finalPython}" -m pip install -r "${reqFile}"`, { stdio: 'inherit', timeout: 120000 });
        out.appendLine('  Engine deps installed ✓');
      }
      if (needsCloud) {
        out.appendLine('Installing cloud classifier dependencies...');
        execSync(`"${finalPython}" -m pip install -r "${cloudReqFile}"`, { stdio: 'inherit', timeout: 120000 });
        out.appendLine('  Cloud deps installed ✓');
      }
    }
  } catch (err: any) {
    out.appendLine(`ERROR: ${err.message}`);
    vscode.window.showErrorMessage(`Orchid setup failed: ${err.message}`);
    return;
  }

  // 4. Generate hook scripts
  const hooksDir = claudeHooksDir();
  if (!fs.existsSync(hooksDir)) fs.mkdirSync(hooksDir, { recursive: true });
  out.appendLine(`Generating hook scripts in ${hooksDir}...`);

  const hooksSrcDir = path.join(finalEngine, 'engine', 'orchid', 'hooks');
  for (const h of HOOK_NAMES) {
    const scriptPath = path.join(hooksDir, h.name);
    const pyPath = path.join(hooksSrcDir, h.py);
    const pyPathForward = pyPath.replace(/\\/g, '/');
    const pythonForward = finalPython.replace(/\\/g, '/');
    const content = `#!/bin/bash\n"${pythonForward}" "${pyPathForward}"\n`;
    fs.writeFileSync(scriptPath, content);
    // Make executable on Unix (no-op on Windows where FS ignores POSIX perms)
    try { fs.chmodSync(scriptPath, 0o755); } catch { /* ignore */ }
    out.appendLine(`  ${h.name}`);
  }

  // 5. Backup + update ~/.claude/settings.json
  const settingsFile = claudeSettingsPath();
  if (!fs.existsSync(path.dirname(settingsFile))) {
    fs.mkdirSync(path.dirname(settingsFile), { recursive: true });
  }
  let settings: any = {};
  if (fs.existsSync(settingsFile)) {
    // Backup
    const backup = `${settingsFile}.backup.${Date.now()}`;
    fs.copyFileSync(settingsFile, backup);
    out.appendLine(`Backed up existing settings.json → ${path.basename(backup)}`);
    try {
      settings = JSON.parse(fs.readFileSync(settingsFile, 'utf-8'));
    } catch {
      out.appendLine('WARNING: existing settings.json is invalid JSON, starting fresh');
      settings = {};
    }
  }

  // Build hooks object (merge with existing non-Orchid hooks)
  const existingHooks = settings.hooks || {};
  const newHooks: Record<string, any[]> = {};

  for (const h of HOOK_NAMES) {
    const hookPath = path.join(hooksDir, h.name).replace(/\\/g, '/');
    const entry: any = {
      hooks: [{
        type: 'command',
        // Quote the path so spaces (e.g., "OneDrive - CodeTrend") don't break it
        command: `bash "${hookPath}"`,
        timeout: h.timeout,
      }],
    };
    if (h.matcher) entry.matcher = h.matcher;

    // Preserve any existing non-Orchid hooks under the same event
    const existing = (existingHooks[h.event] || []).filter((e: any) => {
      const cmd = e.hooks?.[0]?.command || '';
      return !cmd.includes('orchid-') && !cmd.includes('orchid_');
    });
    newHooks[h.event] = [...existing, entry];
  }

  settings.hooks = { ...existingHooks, ...newHooks };
  fs.writeFileSync(settingsFile, JSON.stringify(settings, null, 2));
  out.appendLine(`Updated ${settingsFile}`);

  // 6. Update VS Code settings so backend can start
  const config = vscode.workspace.getConfiguration('orchid');
  await config.update('enginePath', finalEngine, vscode.ConfigurationTarget.Global);
  await config.update('pythonPath', finalPython, vscode.ConfigurationTarget.Global);
  out.appendLine('Saved Orchid settings to VS Code');

  // 7. Cloud credentials — API key in SecretStorage, machine label in settings
  const cloudUrl = config.get<string>('cloudUrl', 'https://orchid.codetrend.com');
  const existingKey = await getCloudApiKey();
  out.appendLine('');
  out.appendLine(`Cloud API: ${cloudUrl}`);
  const apiKey = await pickCloudApiKey(cloudUrl, existingKey);
  if (apiKey === null) {
    out.appendLine('Cloud setup skipped — you can run "Orchid: Set Cloud API Key" later.');
  } else if (!apiKey) {
    await clearCloudApiKey();
    await config.update('cloudMode', 'disabled', vscode.ConfigurationTarget.Global);
    out.appendLine('Cloud disabled (no key given). Running local-only — no mobile notifications.');
  } else {
    out.appendLine('Verifying cloud credentials...');
    const probe = await probeCloud(cloudUrl, apiKey);
    if (!probe.ok) {
      const choice = await vscode.window.showWarningMessage(
        `Could not verify Orchid Cloud: ${probe.error}. Save the key anyway?`,
        'Save anyway', 'Cancel',
      );
      if (choice !== 'Save anyway') {
        out.appendLine('Cloud key NOT saved.');
      } else {
        await setCloudApiKey(apiKey);
        await config.update('cloudMode', 'remote', vscode.ConfigurationTarget.Global);
        out.appendLine('Cloud key saved (unverified).');
      }
    } else {
      await setCloudApiKey(apiKey);
      await config.update('cloudMode', 'remote', vscode.ConfigurationTarget.Global);
      out.appendLine('  Cloud key verified ✓');
    }
  }

  // 8. Machine name for multi-device routing
  const currentMachineName = config.get<string>('machineName', '') || os.hostname();
  const machineName = await pickMachineName(currentMachineName);
  if (machineName) {
    await config.update('machineName', machineName, vscode.ConfigurationTarget.Global);
    out.appendLine(`Machine name: ${machineName}`);
  }

  out.appendLine('');
  out.appendLine('✓ Setup complete!');
  out.appendLine('');
  out.appendLine('Next steps:');
  out.appendLine('  1. Reload VS Code: Ctrl+Shift+P → "Developer: Reload Window"');
  out.appendLine('  2. Start a new Claude Code session');
  out.appendLine('  3. Orchid sidebar → click agent → configure supervision');

  const choice = await vscode.window.showInformationMessage(
    'Orchid setup complete. Reload window now to start the backend?',
    'Reload',
    'Later'
  );
  if (choice === 'Reload') {
    vscode.commands.executeCommand('workbench.action.reloadWindow');
  }
}

async function runUninstall(): Promise<void> {
  const confirm = await vscode.window.showWarningMessage(
    'Remove Orchid hooks from ~/.claude/settings.json and delete hook scripts?',
    'Uninstall',
    'Cancel'
  );
  if (confirm !== 'Uninstall') return;

  const out = vscode.window.createOutputChannel('Orchid Uninstall');
  out.show(true);

  // 1. Remove hook scripts
  const hooksDir = claudeHooksDir();
  for (const h of HOOK_NAMES) {
    const p = path.join(hooksDir, h.name);
    if (fs.existsSync(p)) {
      fs.unlinkSync(p);
      out.appendLine(`Removed ${h.name}`);
    }
  }

  // 2. Clean settings.json
  const settingsFile = claudeSettingsPath();
  if (fs.existsSync(settingsFile)) {
    const backup = `${settingsFile}.backup.${Date.now()}`;
    fs.copyFileSync(settingsFile, backup);
    out.appendLine(`Backed up → ${path.basename(backup)}`);

    try {
      const settings = JSON.parse(fs.readFileSync(settingsFile, 'utf-8'));
      if (settings.hooks) {
        for (const event of Object.keys(settings.hooks)) {
          settings.hooks[event] = (settings.hooks[event] || []).filter((e: any) => {
            const cmd = e.hooks?.[0]?.command || '';
            return !cmd.includes('orchid-') && !cmd.includes('orchid_');
          });
          if (settings.hooks[event].length === 0) {
            delete settings.hooks[event];
          }
        }
        if (Object.keys(settings.hooks).length === 0) {
          delete settings.hooks;
        }
      }
      fs.writeFileSync(settingsFile, JSON.stringify(settings, null, 2));
      out.appendLine('Removed Orchid entries from settings.json');
    } catch (err: any) {
      out.appendLine(`WARNING: could not clean settings.json: ${err.message}`);
    }
  }

  out.appendLine('');
  out.appendLine('✓ Orchid uninstalled from Claude hooks.');
  out.appendLine('(The VS Code extension is still installed — uninstall from the Extensions panel.)');

  vscode.window.showInformationMessage('Orchid hooks removed. You can now uninstall the extension.');
}

async function runSetCloudApiKey(): Promise<void> {
  const config = vscode.workspace.getConfiguration('orchid');
  const cloudUrl = config.get<string>('cloudUrl', 'https://orchid.codetrend.com');
  const existing = await getCloudApiKey();
  const apiKey = await pickCloudApiKey(cloudUrl, existing);
  if (apiKey === null) return;
  if (!apiKey) {
    await clearCloudApiKey();
    await config.update('cloudMode', 'disabled', vscode.ConfigurationTarget.Global);
    vscode.window.showInformationMessage('Orchid Cloud disabled (key cleared).');
    return;
  }
  const probe = await probeCloud(cloudUrl, apiKey);
  if (!probe.ok) {
    const choice = await vscode.window.showWarningMessage(
      `Could not verify Orchid Cloud: ${probe.error}. Save anyway?`,
      'Save anyway', 'Cancel',
    );
    if (choice !== 'Save anyway') return;
  }
  await setCloudApiKey(apiKey);
  await config.update('cloudMode', 'remote', vscode.ConfigurationTarget.Global);
  vscode.window.showInformationMessage(
    probe.ok ? 'Orchid Cloud key saved ✓ — reload window to apply' : 'Orchid Cloud key saved (unverified) — reload window to apply',
    'Reload',
  ).then((choice) => {
    if (choice === 'Reload') vscode.commands.executeCommand('workbench.action.reloadWindow');
  });
}

export function registerSetupCommands(context: vscode.ExtensionContext): void {
  context.subscriptions.push(
    vscode.commands.registerCommand('orchid.setup', () => runSetup()),
    vscode.commands.registerCommand('orchid.uninstall', () => runUninstall()),
    vscode.commands.registerCommand('orchid.setCloudApiKey', () => runSetCloudApiKey()),
  );
}
