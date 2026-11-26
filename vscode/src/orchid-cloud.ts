import { ChildProcess, spawn } from 'child_process';
import * as http from 'http';
import * as path from 'path';
import * as fs from 'fs';
import * as vscode from 'vscode';
import { discoverPython, getOrchidRoot } from './python-discovery';
import { getCloudApiKey } from './secrets';

/**
 * Cloud API lifecycle manager — dev-time auto-spawn of `orchid_cloud.app:app`.
 *
 * Three modes (config: orchid.cloudMode):
 *   - "local-spawn"  (default) → spawn uvicorn locally during activation
 *   - "remote"       → assume a hosted Orchid Cloud at orchid.cloudUrl, no spawn
 *   - "disabled"     → don't use cloud at all; local-only operation
 */

let cloudProcess: ChildProcess | null = null;
let outputChannel: vscode.OutputChannel | null = null;

type CloudMode = 'local-spawn' | 'remote' | 'disabled';

function cfg() {
  const c = vscode.workspace.getConfiguration('orchid');
  return {
    mode: (c.get<string>('cloudMode', 'remote') as CloudMode),
    port: c.get<number>('cloudPort', 8421),
    url: c.get<string>('cloudUrl', 'https://orchid.codetrend.com'),
  };
}

function getOutput(): vscode.OutputChannel {
  if (!outputChannel) outputChannel = vscode.window.createOutputChannel('Orchid Cloud');
  return outputChannel;
}

function checkExistingCloud(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const req = http.get(`http://127.0.0.1:${port}/health`, (res) => {
      let body = '';
      res.on('data', (chunk) => { body += chunk; });
      res.on('end', () => {
        try {
          const data = JSON.parse(body);
          resolve(data.status === 'ok');
        } catch { resolve(false); }
      });
    });
    req.on('error', () => resolve(false));
    req.setTimeout(2000, () => { req.destroy(); resolve(false); });
  });
}

function waitForCloud(port: number, timeoutMs: number): Promise<void> {
  return new Promise((resolve, reject) => {
    const start = Date.now();
    function poll() {
      if (Date.now() - start > timeoutMs) {
        reject(new Error(`Cloud did not start within ${timeoutMs}ms`));
        return;
      }
      const req = http.get(`http://127.0.0.1:${port}/health`, (res) => {
        if (res.statusCode === 200) { res.resume(); resolve(); }
        else { res.resume(); setTimeout(poll, 500); }
      });
      req.on('error', () => setTimeout(poll, 500));
      req.setTimeout(2000, () => { req.destroy(); setTimeout(poll, 500); });
    }
    poll();
  });
}

/**
 * Set env vars the Python backend reads (ORCHID_CLOUD_URL, _API_KEY, _MACHINE_NAME).
 * MUST run before startOrchidBackend() so the spawned Python process inherits them.
 * Safe to call in all modes. Returns false if remote mode is selected but no key
 * is set — caller can surface a "configure" prompt.
 */
export async function applyCloudEnv(): Promise<{ ok: boolean; needsKey: boolean }> {
  const { mode, port, url } = cfg();
  const out = getOutput();
  const apiKey = await getCloudApiKey();

  const machineName = vscode.workspace.getConfiguration('orchid').get<string>('machineName', '');
  if (machineName) process.env.ORCHID_MACHINE_NAME = machineName;

  if (mode === 'disabled') {
    out.appendLine('[cloud] mode=disabled — no cloud connection');
    delete process.env.ORCHID_CLOUD_URL;
    delete process.env.ORCHID_CLOUD_API_KEY;
    return { ok: true, needsKey: false };
  }
  if (mode === 'remote') {
    if (!apiKey) {
      out.appendLine('[cloud] mode=remote but no API key in SecretStorage — cloud calls disabled until configured');
      delete process.env.ORCHID_CLOUD_URL;
      delete process.env.ORCHID_CLOUD_API_KEY;
      return { ok: false, needsKey: true };
    }
    process.env.ORCHID_CLOUD_URL = url;
    process.env.ORCHID_CLOUD_API_KEY = apiKey;
    out.appendLine(`[cloud] mode=remote → ${url}`);
    return { ok: true, needsKey: false };
  }
  // local-spawn
  process.env.ORCHID_CLOUD_URL = `http://127.0.0.1:${port}`;
  process.env.ORCHID_CLOUD_API_KEY = apiKey || 'dev-local-key';
  return { ok: true, needsKey: false };
}

export async function startOrchidCloud(): Promise<void> {
  const { mode, port } = cfg();
  const out = getOutput();

  if (mode !== 'local-spawn') {
    return; // remote + disabled handled by applyCloudEnv
  }

  const alreadyRunning = await checkExistingCloud(port);
  if (alreadyRunning) {
    out.appendLine(`[cloud] Already running on port ${port}`);
    return;
  }

  let pythonPath: string;
  let orchidRoot: string;
  try {
    pythonPath = discoverPython();
    orchidRoot = getOrchidRoot();
  } catch (err: any) {
    out.appendLine(`[cloud] ${err.message}`);
    return;
  }

  const cloudDir = path.join(orchidRoot, 'cloud');
  if (!fs.existsSync(path.join(cloudDir, 'orchid_cloud', 'app.py'))) {
    out.appendLine(`[cloud] Cloud package not found at ${cloudDir} — skipping. Set orchid.cloudMode = "remote" or "disabled" if you don't want local cloud.`);
    return;
  }

  out.appendLine(`[cloud] Python: ${pythonPath}`);
  out.appendLine(`[cloud] Cloud dir: ${cloudDir}`);
  out.appendLine(`[cloud] Starting on port ${port}...`);

  const apiKey = (await getCloudApiKey()) || 'dev-local-key';
  cloudProcess = spawn(
    pythonPath,
    ['-m', 'uvicorn', 'orchid_cloud.app:app', '--host', '127.0.0.1', '--port', String(port), '--log-level', 'warning'],
    {
      cwd: cloudDir,
      stdio: ['pipe', 'pipe', 'pipe'],
      env: {
        ...process.env,
        ORCHID_CLOUD_API_KEYS: apiKey,
        // AWS creds inherit from user's env / ~/.aws — boto3 picks them up automatically
      },
    },
  );

  cloudProcess.stdout?.on('data', (d: Buffer) => out.appendLine(d.toString().trimEnd()));
  cloudProcess.stderr?.on('data', (d: Buffer) => out.appendLine(d.toString().trimEnd()));
  cloudProcess.on('exit', (code) => {
    out.appendLine(`[cloud] Exited (code ${code})`);
    cloudProcess = null;
  });

  try {
    await waitForCloud(port, 15000);
    out.appendLine('[cloud] Ready');
  } catch (err: any) {
    out.appendLine(`[cloud] ${err.message} — running local-only until cloud is reachable`);
  }
}

export async function stopOrchidCloud(): Promise<void> {
  if (cloudProcess) {
    getOutput().appendLine('[cloud] Stopping...');
    cloudProcess.kill();
    cloudProcess = null;
  }
}

export function isCloudRunning(): boolean {
  return cloudProcess !== null;
}
