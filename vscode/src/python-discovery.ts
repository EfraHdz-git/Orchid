import * as path from 'path';
import * as fs from 'fs';
import { execSync } from 'child_process';
import * as vscode from 'vscode';

/**
 * Find the Orchid engine directory.
 * Resolution: orchid.enginePath setting → sibling engine/ → parent search.
 */
export function getOrchidRoot(): string {
  const config = vscode.workspace.getConfiguration('orchid');
  const configured = config.get<string>('enginePath', '');
  if (configured && fs.existsSync(configured)) {
    return configured;
  }

  // Search from extension path upward for an engine/ directory with orchid/cli.py
  const extensionDir = path.resolve(__dirname, '..');
  let dir = extensionDir;
  for (let i = 0; i < 5; i++) {
    const candidate = path.join(dir, 'engine');
    if (fs.existsSync(path.join(candidate, 'orchid', 'cli.py'))) {
      return dir;
    }
    dir = path.dirname(dir);
  }

  // Fallback: try workspace folder parent
  const workspaceFolder = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
  if (workspaceFolder) {
    const wsCandidate = path.join(workspaceFolder, '..', 'orchid', 'engine');
    if (fs.existsSync(path.join(wsCandidate, 'orchid', 'cli.py'))) {
      return path.join(workspaceFolder, '..', 'orchid');
    }
  }

  throw new Error('Could not find Orchid engine directory. Set orchid.enginePath in VS Code settings.');
}

/**
 * Discover the Python executable.
 * Resolution: orchid.pythonPath setting → ORCHID_PYTHON_PATH env → local venv → system python.
 */
export function discoverPython(): string {
  const config = vscode.workspace.getConfiguration('orchid');
  const configured = config.get<string>('pythonPath', '');
  if (configured && fs.existsSync(configured)) {
    return configured;
  }

  const envPath = process.env.ORCHID_PYTHON_PATH;
  if (envPath && fs.existsSync(envPath)) {
    return envPath;
  }

  const orchidRoot = getOrchidRoot();
  const venvPaths = [
    path.join(orchidRoot, 'engine', 'venv', 'Scripts', 'python.exe'),
    path.join(orchidRoot, 'engine', 'venv', 'bin', 'python'),
    path.join(orchidRoot, 'venv', 'Scripts', 'python.exe'),
    path.join(orchidRoot, 'venv', 'bin', 'python'),
  ];
  for (const p of venvPaths) {
    if (fs.existsSync(p)) {
      return p;
    }
  }

  for (const cmd of ['python', 'python3']) {
    try {
      const result = execSync(`${cmd} --version`, { timeout: 5000, stdio: 'pipe' });
      if (result.toString().includes('Python 3')) {
        return cmd;
      }
    } catch {}
  }

  throw new Error('Could not find Python 3. Set orchid.pythonPath in VS Code settings.');
}
