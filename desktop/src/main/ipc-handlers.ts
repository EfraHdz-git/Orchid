import { ipcMain, BrowserWindow } from 'electron';
import {
  createSession,
  listSessions,
  destroySession,
  writeToSession,
  resizeSession,
  sendReplyToSession,
  findConversationFile,
  onTerminalData,
  onTerminalExit,
  onSessionUpdated,
} from './session-manager';
import { getBackendPort } from './python-backend';

let dashboardWindow: BrowserWindow | null = null;
let sessionsWindow: BrowserWindow | null = null;

export function setDashboardWindow(win: BrowserWindow): void {
  dashboardWindow = win;
}

export function setSessionsWindow(win: BrowserWindow | null): void {
  sessionsWindow = win;
}

function sendToDashboard(channel: string, ...args: unknown[]): void {
  if (dashboardWindow && !dashboardWindow.isDestroyed()) {
    dashboardWindow.webContents.send(channel, ...args);
  }
}

function sendToSessions(channel: string, ...args: unknown[]): void {
  if (sessionsWindow && !sessionsWindow.isDestroyed()) {
    sessionsWindow.webContents.send(channel, ...args);
  }
}

export function registerIpcHandlers(): void {
  // ── Session lifecycle ──

  ipcMain.handle('session:create', (_event, name: string) => {
    // NOTE: This handler gets overridden in index.ts to also manage the Sessions window
    return createSession(name);
  });

  ipcMain.handle('session:list', () => {
    return listSessions();
  });

  ipcMain.handle('session:close', (_event, id: string) => {
    destroySession(id);
    sendToSessions('session:tab-closed', id);
  });

  // ── Terminal I/O (all goes to Sessions window) ──

  ipcMain.on('terminal:input', (_event, { id, data }: { id: string; data: string }) => {
    writeToSession(id, data);
  });

  ipcMain.on('terminal:resize', (_event, { id, cols, rows }: { id: string; cols: number; rows: number }) => {
    resizeSession(id, cols, rows);
  });


  // ── Reply via claude -r ──

  ipcMain.handle('session:reply', async (_event, { conversationFile, message }: { conversationFile: string; message: string }) => {
    const file = findConversationFile(conversationFile);
    if (!file) {
      return { success: false, error: 'Session not found' };
    }
    return await sendReplyToSession(file, message);
  });

  // ── Backend info ──

  ipcMain.handle('backend:port', () => {
    return getBackendPort();
  });

  // ── Route PTY data to Sessions window ──

  onTerminalData((sessionId, data) => {
    sendToSessions('terminal:data', { id: sessionId, data });
  });

  onTerminalExit((sessionId, exitCode) => {
    sendToSessions('terminal:exit', { id: sessionId, exitCode });
    sendToDashboard('session:updated', { id: sessionId, status: 'exited', exitCode });
  });

  onSessionUpdated((session) => {
    sendToSessions('session:updated', session);
    sendToDashboard('session:updated', session);
  });
}
