import * as path from 'path';
import * as fs from 'fs';
import { execSync } from 'child_process';

/**
 * Orchid project root (one level up from desktop/).
 * At runtime __dirname = orchid/desktop/dist/main/
 * So: .. -> dist/, .. -> desktop/, .. -> orchid/
 */
export function getOrchidRoot(): string {
  return path.resolve(__dirname, '..', '..', '..');
}

/**
 * Discover the Python executable to use for the backend.
 *
 * Resolution order:
 * 1. ORCHID_PYTHON_PATH env var (explicit override)
 * 2. Local venv at ../venv/Scripts/python.exe (Windows) or ../venv/bin/python
 * 3. System `python` on PATH
 * 4. System `python3` on PATH
 */
export function discoverPython(): string {
  // 1. Explicit override
  const envPath = process.env.ORCHID_PYTHON_PATH;
  if (envPath && fs.existsSync(envPath)) {
    return envPath;
  }

  // 2. Local venv (check engine/ first, then root for backwards compat)
  const orchidRoot = getOrchidRoot();
  const venvPaths = [
    path.join(orchidRoot, 'engine', 'venv', 'Scripts', 'python.exe'), // Windows (engine/)
    path.join(orchidRoot, 'engine', 'venv', 'bin', 'python'),         // Unix (engine/)
    path.join(orchidRoot, 'venv', 'Scripts', 'python.exe'),           // Windows (root fallback)
    path.join(orchidRoot, 'venv', 'bin', 'python'),                   // Unix (root fallback)
  ];
  for (const p of venvPaths) {
    if (fs.existsSync(p)) {
      return p;
    }
  }

  // 3-4. System Python
  for (const cmd of ['python', 'python3']) {
    try {
      const result = execSync(`${cmd} --version`, { timeout: 5000, stdio: 'pipe' });
      if (result.toString().includes('Python 3')) {
        return cmd;
      }
    } catch {
      // Not found, try next
    }
  }

  throw new Error(
    'Could not find Python 3. Set ORCHID_PYTHON_PATH or create a venv at orchid/venv/'
  );
}
