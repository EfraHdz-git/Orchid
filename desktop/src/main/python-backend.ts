import { ChildProcess, spawn } from 'child_process';
import * as http from 'http';
import * as path from 'path';
import { discoverPython, getOrchidRoot } from './python-discovery';

let pythonProcess: ChildProcess | null = null;
const ORCHID_PORT = 8420;

export function getBackendPort(): number {
  return ORCHID_PORT;
}

/**
 * Check if the backend is already running on the expected port.
 * Returns true if an existing instance responds.
 */
function checkExistingBackend(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const req = http.get(`http://127.0.0.1:${port}/api/status`, (res) => {
      resolve(res.statusCode === 200);
      res.resume();
    });
    req.on('error', () => resolve(false));
    req.setTimeout(2000, () => {
      req.destroy();
      resolve(false);
    });
  });
}

/**
 * Poll the health endpoint until it responds or timeout.
 */
function waitForBackend(port: number, timeoutMs: number): Promise<void> {
  return new Promise((resolve, reject) => {
    const start = Date.now();

    function poll() {
      if (Date.now() - start > timeoutMs) {
        reject(new Error(`Backend did not start within ${timeoutMs}ms`));
        return;
      }

      const req = http.get(`http://127.0.0.1:${port}/api/status`, (res) => {
        if (res.statusCode === 200) {
          res.resume();
          resolve();
        } else {
          res.resume();
          setTimeout(poll, 500);
        }
      });
      req.on('error', () => setTimeout(poll, 500));
      req.setTimeout(2000, () => {
        req.destroy();
        setTimeout(poll, 500);
      });
    }

    poll();
  });
}

/**
 * Start the Python FastAPI backend.
 * If an instance is already running on the port, connect to it instead.
 */
export async function startPythonBackend(): Promise<void> {
  // Check for existing instance (e.g. user ran `orchid watch` from CLI)
  const alreadyRunning = await checkExistingBackend(ORCHID_PORT);
  if (alreadyRunning) {
    console.log(`[python] Backend already running on port ${ORCHID_PORT}, connecting to existing instance`);
    return;
  }

  const pythonPath = discoverPython();
  const orchidRoot = getOrchidRoot();

  console.log(`[python] Using: ${pythonPath}`);
  const engineDir = path.join(orchidRoot, 'engine');
  console.log(`[python] CWD: ${engineDir}`);

  pythonProcess = spawn(
    pythonPath,
    ['-m', 'orchid.cli', 'watch', '--no-voice', '--port', String(ORCHID_PORT)],
    {
      cwd: path.join(orchidRoot, 'engine'),
      stdio: ['pipe', 'pipe', 'pipe'],
      env: { ...process.env },
    }
  );

  pythonProcess.stdout?.on('data', (data: Buffer) => {
    console.log(`[python] ${data.toString().trimEnd()}`);
  });

  pythonProcess.stderr?.on('data', (data: Buffer) => {
    console.error(`[python] ${data.toString().trimEnd()}`);
  });

  pythonProcess.on('exit', (code) => {
    console.log(`[python] Process exited with code ${code}`);
    pythonProcess = null;
  });

  await waitForBackend(ORCHID_PORT, 15000);
}

export async function stopPythonBackend(): Promise<void> {
  if (pythonProcess) {
    console.log('[python] Stopping backend...');
    pythonProcess.kill();
    pythonProcess = null;
  }
}
