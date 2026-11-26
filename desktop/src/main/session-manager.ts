import * as pty from 'node-pty';
import * as path from 'path';
import * as fs from 'fs';
import * as os from 'os';
import * as crypto from 'crypto';
import { spawn as cpSpawn, ChildProcess } from 'child_process';

// ── Session Model ──

export interface OrchidSession {
  id: string;
  name: string;
  mode: 'control' | 'watch' | 'background';
  status: 'starting' | 'active' | 'exited';
  pid: number | null;
  jsonlFile: string | null;
  agentName: string | null;
  tabId: string;
  createdAt: number;
  exitCode: number | null;
  conversationUuid: string | null;
  briefId: string | null;
}

interface SessionInternal extends OrchidSession {
  ptyHandle: pty.IPty | null;
  bgProcess: ChildProcess | null;    // Background mode: long-lived stream-json process
  jsonlWatcher: ReturnType<typeof setInterval> | null;
  jsonlFileOffset: number;
}

// ── State ──

const sessions = new Map<string, SessionInternal>();

// Callback for emitting events to the renderer
let onDataCallback: ((sessionId: string, data: string) => void) | null = null;
let onExitCallback: ((sessionId: string, exitCode: number | null) => void) | null = null;
let onSessionUpdatedCallback: ((session: OrchidSession) => void) | null = null;

// ── Event Wiring ──

export function onTerminalData(cb: (sessionId: string, data: string) => void): void {
  onDataCallback = cb;
}

export function onTerminalExit(cb: (sessionId: string, exitCode: number | null) => void): void {
  onExitCallback = cb;
}

export function onSessionUpdated(cb: (session: OrchidSession) => void): void {
  onSessionUpdatedCallback = cb;
}

// ── Public API ──

/**
 * Create a new session. Control mode uses PTY, Background mode uses stream-json.
 */
export function createSession(name: string, mode: 'control' | 'background' = 'control', initialInstruction?: string): OrchidSession {
  if (mode === 'background') {
    return createBackgroundSession(name, initialInstruction || '');
  }
  return createControlSession(name);
}

/**
 * Create a Control session — spawns `claude` in a PTY with terminal UI.
 */
function createControlSession(name: string): OrchidSession {
  const id = crypto.randomUUID();
  const tabId = `tab-${id}`;
  const createdAt = Date.now();
  const existingJsonlFiles = getClaudeJsonlFiles();

  const shell = process.platform === 'win32' ? 'cmd.exe' : '/bin/bash';
  const shellArgs = process.platform === 'win32' ? ['/c', 'claude'] : ['-c', 'claude'];

  const sessionEnv = {
    ...process.env,
    CLAUDE_CODE_SSE_PORT: '',
    TERM_PROGRAM: 'orchid',
  };

  const ptyProcess = pty.spawn(shell, shellArgs, {
    name: 'xterm-256color',
    cols: 120,
    rows: 30,
    cwd: os.homedir(),
    env: sessionEnv as Record<string, string>,
  });

  const session: SessionInternal = {
    id, name, mode: 'control', status: 'starting',
    pid: ptyProcess.pid, jsonlFile: null, agentName: null, tabId, createdAt,
    exitCode: null, conversationUuid: null, briefId: null,
    ptyHandle: ptyProcess, bgProcess: null,
    jsonlWatcher: null, jsonlFileOffset: 0,
  };

  sessions.set(id, session);

  ptyProcess.onData((data) => {
    if (session.status === 'starting') {
      session.status = 'active';
      notifyUpdated(session);
    }
    onDataCallback?.(id, data);
  });

  ptyProcess.onExit(({ exitCode }) => {
    session.status = 'exited';
    session.exitCode = exitCode;
    session.ptyHandle = null;
    stopJsonlWatcher(session);
    notifyUpdated(session);
    onExitCallback?.(id, exitCode);
  });

  startJsonlCorrelation(session, existingJsonlFiles);
  return toPublic(session);
}

/**
 * Create a Background session — spawns `claude` with stream-json (no PTY, no terminal).
 * The initial instruction is sent as the first NDJSON message on stdin.
 * Follow-up messages (replies from dashboard) also go through stdin.
 */
function createBackgroundSession(name: string, initialInstruction: string): OrchidSession {
  const id = crypto.randomUUID();
  const tabId = `tab-${id}`;
  const createdAt = Date.now();
  const existingJsonlFiles = getClaudeJsonlFiles();

  console.log(`[background] Creating session ${id}: "${name}"`);

  const child = cpSpawn('claude', [
    '--input-format', 'stream-json',
    '--output-format', 'stream-json',
    '--verbose',
  ], {
    cwd: os.homedir(),
    env: {
      ...process.env,
      CLAUDE_CODE_SSE_PORT: '',
      TERM_PROGRAM: 'orchid',
    },
    stdio: ['pipe', 'pipe', 'pipe'],
    shell: true,
  });

  const session: SessionInternal = {
    id, name, mode: 'background', status: 'starting',
    pid: child.pid ?? null, jsonlFile: null, agentName: null, tabId, createdAt,
    exitCode: null, conversationUuid: null, briefId: null,
    ptyHandle: null, bgProcess: child,
    jsonlWatcher: null, jsonlFileOffset: 0,
  };

  sessions.set(id, session);

  // Monitor stdout for stream-json responses
  child.stdout?.on('data', (data: Buffer) => {
    const text = data.toString();
    const lines = text.split('\n').filter((l: string) => l.trim());

    if (session.status === 'starting') {
      session.status = 'active';
      notifyUpdated(session);
    }

    for (const line of lines) {
      try {
        const json = JSON.parse(line);
        console.log(`[background:${id}] ${json.type || 'unknown'}: ${JSON.stringify(json).substring(0, 120)}`);

        if (json.type === 'result') {
          console.log(`[background:${id}] Task result: ${(json.result || '').substring(0, 200)}`);
        }
      } catch {
        // Non-JSON output
        console.log(`[background:${id}] raw: ${line.substring(0, 120)}`);
      }
    }
  });

  // Monitor stderr for errors
  child.stderr?.on('data', (data: Buffer) => {
    const text = data.toString().trim();
    if (text) {
      console.warn(`[background:${id}] stderr: ${text.substring(0, 200)}`);
    }
  });

  // Handle exit
  child.on('close', (code) => {
    console.log(`[background:${id}] exited with code ${code}`);
    session.status = 'exited';
    session.exitCode = code;
    session.bgProcess = null;
    stopJsonlWatcher(session);
    notifyUpdated(session);
    onExitCallback?.(id, code);
  });

  child.on('error', (err) => {
    console.error(`[background:${id}] spawn error: ${err.message}`);
  });

  // Send the initial instruction as the first message
  if (initialInstruction) {
    const msg = JSON.stringify({
      type: 'user',
      message: { role: 'user', content: initialInstruction },
    });
    console.log(`[background:${id}] Sending initial instruction: "${initialInstruction.substring(0, 80)}"`);
    child.stdin?.write(msg + '\n');
    // Do NOT close stdin — we need it for follow-up messages
  }

  // Start JSONL correlation (Claude still writes to JSONL in stream-json mode)
  startJsonlCorrelation(session, existingJsonlFiles);

  return toPublic(session);
}

export function listSessions(): OrchidSession[] {
  return Array.from(sessions.values()).map(toPublic);
}

export function getSession(id: string): OrchidSession | null {
  const s = sessions.get(id);
  return s ? toPublic(s) : null;
}

export function writeToSession(id: string, data: string): void {
  sessions.get(id)?.ptyHandle?.write(data);
}

export function resizeSession(id: string, cols: number, rows: number): void {
  sessions.get(id)?.ptyHandle?.resize(cols, rows);
}

export function destroySession(id: string): void {
  const session = sessions.get(id);
  if (!session) return;

  stopJsonlWatcher(session);
  if (session.ptyHandle) {
    session.ptyHandle.kill();
    session.ptyHandle = null;
  }
  if (session.bgProcess) {
    session.bgProcess.stdin?.end();
    session.bgProcess.kill();
    session.bgProcess = null;
  }
  sessions.delete(id);
}

export function destroyAllSessions(): void {
  for (const id of sessions.keys()) {
    destroySession(id);
  }
}

/**
 * Send a reply to a session.
 * - Background sessions: write directly to the live process stdin (fast, no new process)
 * - Control sessions: spawn a one-shot `claude --resume` with stream-json (separate process)
 */
export function sendReplyToSession(conversationFile: string, message: string): Promise<{ success: boolean; response?: string; error?: string }> {
  // Check if this is a background session with a live process
  const bgSession = findBackgroundSessionByFile(conversationFile);
  if (bgSession?.bgProcess?.stdin) {
    return sendToBackgroundProcess(bgSession, message);
  }

  // Control mode: spawn a one-shot --resume process
  return sendViaResume(conversationFile, message);
}

/**
 * Send a message to a live background process via stdin.
 */
function sendToBackgroundProcess(session: SessionInternal, message: string): Promise<{ success: boolean; response?: string; error?: string }> {
  return new Promise((resolve) => {
    if (!session.bgProcess?.stdin) {
      resolve({ success: false, error: 'Background process stdin not available' });
      return;
    }

    const msg = JSON.stringify({
      type: 'user',
      message: { role: 'user', content: message },
    });

    console.log(`[background:${session.id}] Sending reply: "${message.substring(0, 80)}"`);

    try {
      session.bgProcess.stdin.write(msg + '\n');
      resolve({ success: true, response: '' });
    } catch (err: any) {
      console.error(`[background:${session.id}] Failed to write to stdin: ${err.message}`);
      resolve({ success: false, error: err.message });
    }
  });
}

/**
 * Find a background session by its JSONL conversation file.
 */
function findBackgroundSessionByFile(conversationFile: string): SessionInternal | null {
  const normalized = conversationFile.replace(/\\/g, '/').toLowerCase();
  for (const s of sessions.values()) {
    if (s.mode === 'background' && s.bgProcess && s.jsonlFile) {
      const sf = s.jsonlFile.replace(/\\/g, '/').toLowerCase();
      if (sf === normalized || sf.includes(normalized) || normalized.includes(sf)) {
        return s;
      }
    }
  }
  return null;
}

/**
 * Send a reply via a one-shot `claude --resume` process (for Control mode sessions).
 */
function sendViaResume(conversationFile: string, message: string): Promise<{ success: boolean; response?: string; error?: string }> {
  return new Promise((resolve) => {
    const sessionUuid = path.basename(conversationFile, '.jsonl');
    if (!sessionUuid || sessionUuid.length < 10) {
      resolve({ success: false, error: 'Invalid conversation file' });
      return;
    }

    console.log(`[reply] Sending via --resume (session ${sessionUuid}): "${message.substring(0, 80)}"`);

    const child = cpSpawn('claude', [
      '--input-format', 'stream-json',
      '--output-format', 'stream-json',
      '--verbose',
      '--resume', sessionUuid,
    ], {
      cwd: os.homedir(),
      env: { ...process.env },
      stdio: ['pipe', 'pipe', 'pipe'],
      shell: true,
    });

    let result = '';
    let error = '';

    child.stdout?.on('data', (data: Buffer) => {
      const lines = data.toString().split('\n').filter((l: string) => l.trim());
      for (const line of lines) {
        try {
          const json = JSON.parse(line);
          if (json.type === 'result') {
            result = json.result || '';
            console.log(`[reply] Claude responded: ${result.substring(0, 100)}`);
          }
        } catch {}
      }
    });

    child.stderr?.on('data', (data: Buffer) => {
      error += data.toString();
    });

    child.on('close', (code) => {
      if (result) {
        resolve({ success: true, response: result });
      } else if (code === 0) {
        resolve({ success: true, response: '' });
      } else {
        console.error(`[reply] Failed (code ${code}): ${error}`);
        resolve({ success: false, error: error || `Exit code ${code}` });
      }
    });

    child.on('error', (err) => {
      console.error(`[reply] Spawn error: ${err.message}`);
      resolve({ success: false, error: err.message });
    });

    const msg = JSON.stringify({
      type: 'user',
      message: { role: 'user', content: message },
    });
    child.stdin?.write(msg + '\n');
    child.stdin?.end();
  });
}

/**
 * Find the conversation file for a session, searching by Orchid session ID
 * or by conversation file path.
 */
export function findConversationFile(query: string): string | null {
  // Direct match by Orchid session ID
  const session = sessions.get(query);
  if (session?.jsonlFile) return session.jsonlFile;

  // Match by conversation file path
  for (const s of sessions.values()) {
    if (s.jsonlFile && (s.jsonlFile === query || s.jsonlFile.includes(query) || query.includes(s.jsonlFile))) {
      return s.jsonlFile;
    }
  }

  // If query looks like a file path itself, return it directly
  if (query.endsWith('.jsonl') && fs.existsSync(query)) {
    return query;
  }

  return null;
}

// ── JSONL File Correlation ──

/**
 * Get all JSONL files from Claude's project directories.
 * Claude stores conversations at ~/.claude/projects/<hash>/*.jsonl
 */
function getClaudeJsonlFiles(): Map<string, number> {
  const files = new Map<string, number>();
  const claudeProjectsDir = path.join(os.homedir(), '.claude', 'projects');

  if (!fs.existsSync(claudeProjectsDir)) return files;

  try {
    const projects = fs.readdirSync(claudeProjectsDir);
    for (const project of projects) {
      const projectPath = path.join(claudeProjectsDir, project);
      const stat = fs.statSync(projectPath);
      if (!stat.isDirectory()) continue;

      const entries = fs.readdirSync(projectPath);
      for (const entry of entries) {
        if (!entry.endsWith('.jsonl')) continue;
        const filePath = path.join(projectPath, entry);
        const fileStat = fs.statSync(filePath);
        files.set(filePath, fileStat.mtimeMs);
      }
    }
  } catch {
    // Permission errors, etc.
  }

  return files;
}

/**
 * After spawning a Claude PTY, poll for new/modified JSONL files.
 * The first new or recently-modified file is likely this session's conversation.
 */
function startJsonlCorrelation(
  session: SessionInternal,
  baselineFiles: Map<string, number>
): void {
  let attempts = 0;
  const maxAttempts = 60; // 30 seconds at 500ms intervals

  session.jsonlWatcher = setInterval(() => {
    attempts++;
    if (attempts > maxAttempts || session.jsonlFile) {
      stopJsonlWatcher(session);
      return;
    }

    const currentFiles = getClaudeJsonlFiles();

    // Look for new files that didn't exist before
    for (const [filePath, mtime] of currentFiles) {
      const baselineMtime = baselineFiles.get(filePath);

      // New file (didn't exist before spawning)
      if (baselineMtime === undefined && mtime > session.createdAt - 5000) {
        session.jsonlFile = filePath;
        session.conversationUuid = path.basename(filePath, '.jsonl');
        console.log(`[session] ${session.id} correlated to ${filePath} (new file, uuid=${session.conversationUuid})`);
        notifyUpdated(session);
        stopJsonlWatcher(session);
        return;
      }

      // Existing file modified after session creation
      if (baselineMtime !== undefined && mtime > baselineMtime && mtime > session.createdAt - 1000) {
        session.jsonlFile = filePath;
        session.conversationUuid = path.basename(filePath, '.jsonl');
        console.log(`[session] ${session.id} correlated to ${filePath} (modified, uuid=${session.conversationUuid})`);
        notifyUpdated(session);
        stopJsonlWatcher(session);
        return;
      }
    }
  }, 500);
}

function stopJsonlWatcher(session: SessionInternal): void {
  if (session.jsonlWatcher) {
    clearInterval(session.jsonlWatcher);
    session.jsonlWatcher = null;
  }
}

// ── Helpers ──

function toPublic(s: SessionInternal): OrchidSession {
  return {
    id: s.id,
    name: s.name,
    mode: s.mode,
    status: s.status,
    pid: s.pid,
    jsonlFile: s.jsonlFile,
    agentName: s.agentName,
    tabId: s.tabId,
    createdAt: s.createdAt,
    exitCode: s.exitCode,
    conversationUuid: s.conversationUuid,
    briefId: s.briefId,
  };
}

function notifyUpdated(session: SessionInternal): void {
  onSessionUpdatedCallback?.(toPublic(session));
}
