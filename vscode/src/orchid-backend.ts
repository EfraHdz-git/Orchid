import { ChildProcess, spawn } from 'child_process';
import * as http from 'http';
import * as path from 'path';
import * as vscode from 'vscode';
import { discoverPython, getOrchidRoot } from './python-discovery';

let pythonProcess: ChildProcess | null = null;
let outputChannel: vscode.OutputChannel | null = null;

function getPort(): number {
  return vscode.workspace.getConfiguration('orchid').get<number>('port', 8420);
}

function getOutput(): vscode.OutputChannel {
  if (!outputChannel) {
    outputChannel = vscode.window.createOutputChannel('Orchid');
  }
  return outputChannel;
}

function checkExistingBackend(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const req = http.get(`http://127.0.0.1:${port}/api/status`, (res) => {
      let body = '';
      res.on('data', (chunk) => { body += chunk; });
      res.on('end', () => {
        try {
          const data = JSON.parse(body);
          // Verify it's actually Orchid, not some other server on this port
          resolve(data.status === 'running' || data.status === 'not_running');
        } catch {
          resolve(false);
        }
      });
    });
    req.on('error', () => resolve(false));
    req.setTimeout(2000, () => { req.destroy(); resolve(false); });
  });
}

function waitForBackend(port: number, timeoutMs: number): Promise<void> {
  return new Promise((resolve, reject) => {
    const start = Date.now();
    function poll() {
      if (Date.now() - start > timeoutMs) {
        reject(new Error(`Orchid backend did not start within ${timeoutMs}ms`));
        return;
      }
      const req = http.get(`http://127.0.0.1:${port}/api/status`, (res) => {
        if (res.statusCode === 200) { res.resume(); resolve(); }
        else { res.resume(); setTimeout(poll, 500); }
      });
      req.on('error', () => setTimeout(poll, 500));
      req.setTimeout(2000, () => { req.destroy(); setTimeout(poll, 500); });
    }
    poll();
  });
}

export async function startOrchidBackend(): Promise<void> {
  const port = getPort();
  const out = getOutput();

  const alreadyRunning = await checkExistingBackend(port);
  if (alreadyRunning) {
    out.appendLine(`[orchid] Backend already running on port ${port}`);
    return;
  }

  let pythonPath: string;
  let orchidRoot: string;
  try {
    pythonPath = discoverPython();
    orchidRoot = getOrchidRoot();
  } catch (err: any) {
    out.appendLine(`[orchid] ${err.message}`);
    vscode.window.showWarningMessage(`Orchid: ${err.message}`);
    return;
  }

  const engineDir = path.join(orchidRoot, 'engine');
  out.appendLine(`[orchid] Python: ${pythonPath}`);
  out.appendLine(`[orchid] Engine: ${engineDir}`);
  out.appendLine(`[orchid] Starting backend on port ${port}...`);

  pythonProcess = spawn(
    pythonPath,
    ['-m', 'orchid.cli', 'watch', '--no-voice', '--port', String(port)],
    {
      cwd: engineDir,
      stdio: ['pipe', 'pipe', 'pipe'],
      env: { ...process.env },
    }
  );

  pythonProcess.stdout?.on('data', (data: Buffer) => {
    out.appendLine(data.toString().trimEnd());
  });
  pythonProcess.stderr?.on('data', (data: Buffer) => {
    out.appendLine(data.toString().trimEnd());
  });
  pythonProcess.on('exit', (code) => {
    out.appendLine(`[orchid] Backend exited (code ${code})`);
    pythonProcess = null;
  });

  try {
    await waitForBackend(port, 15000);
    out.appendLine('[orchid] Backend ready');
  } catch (err: any) {
    out.appendLine(`[orchid] ${err.message}`);
    vscode.window.showWarningMessage('Orchid: Backend failed to start. Check Output panel.');
  }
}

export async function stopOrchidBackend(): Promise<void> {
  if (pythonProcess) {
    getOutput().appendLine('[orchid] Stopping backend...');
    pythonProcess.kill();
    pythonProcess = null;
  }
}

export function isBackendRunning(): boolean {
  return pythonProcess !== null;
}
