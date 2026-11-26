import { app, BrowserWindow, ipcMain } from 'electron';
import * as path from 'path';
import { startPythonBackend, stopPythonBackend } from './python-backend';
import { registerIpcHandlers, setDashboardWindow, setSessionsWindow } from './ipc-handlers';
import { createSession, destroyAllSessions } from './session-manager';
import { getSavedBounds, trackWindowState } from './window-state';

let dashboardWindow: BrowserWindow | null = null;
let sessionsWindow: BrowserWindow | null = null;

function createDashboardWindow(): void {
  const bounds = getSavedBounds('dashboard', { x: 100, y: 100, width: 1200, height: 800 });

  dashboardWindow = new BrowserWindow({
    ...bounds,
    minWidth: 800,
    minHeight: 500,
    title: 'Orchid',
    backgroundColor: '#0d1117',
    show: false,
    webPreferences: {
      preload: path.join(__dirname, '../preload/index.js'),
      contextIsolation: true,
      nodeIntegration: false,
    },
  });

  trackWindowState('dashboard', dashboardWindow);
  setDashboardWindow(dashboardWindow);
  dashboardWindow.loadFile(path.join(__dirname, '../../src/renderer/index.html'));

  dashboardWindow.once('ready-to-show', () => {
    dashboardWindow!.show();
  });

  dashboardWindow.on('closed', () => {
    dashboardWindow = null;
  });
}

function createSessionsWindow(): BrowserWindow {
  const bounds = getSavedBounds('sessions', { x: 500, y: 100, width: 950, height: 700 });

  sessionsWindow = new BrowserWindow({
    ...bounds,
    minWidth: 600,
    minHeight: 400,
    title: 'Orchid — Sessions',
    backgroundColor: '#0d1117',
    webPreferences: {
      preload: path.join(__dirname, '../preload/index.js'),
      contextIsolation: true,
      nodeIntegration: false,
    },
  });

  trackWindowState('sessions', sessionsWindow);
  setSessionsWindow(sessionsWindow);
  sessionsWindow.loadFile(path.join(__dirname, '../../src/renderer/sessions.html'));

  sessionsWindow.on('closed', () => {
    sessionsWindow = null;
    setSessionsWindow(null);
  });

  return sessionsWindow;
}

function ensureSessionsWindow(): BrowserWindow {
  if (!sessionsWindow || sessionsWindow.isDestroyed()) {
    return createSessionsWindow();
  }
  sessionsWindow.focus();
  return sessionsWindow;
}

app.whenReady().then(async () => {
  registerIpcHandlers();

  // Override session:create to also manage the Sessions window
  ipcMain.removeHandler('session:create');
  ipcMain.handle('session:create', (_event, name: string, mode: 'control' | 'background' = 'control', initialInstruction?: string) => {
    const session = createSession(name, mode, initialInstruction);

    // Only open Sessions window for control mode (visible terminal)
    if (mode === 'control') {
      const win = ensureSessionsWindow();
      win.webContents.once('did-finish-load', () => {
        win.webContents.send('session:add-tab', session);
      });
      if (!win.webContents.isLoading()) {
        win.webContents.send('session:add-tab', session);
      }
    }
    // Background mode: stream-json process, no terminal window

    return session;
  });

  // Focus a specific session tab in the Sessions window
  ipcMain.on('sessions:focus-tab', (_event, sessionId: string) => {
    if (sessionsWindow && !sessionsWindow.isDestroyed()) {
      sessionsWindow.focus();
      sessionsWindow.webContents.send('session:focus-tab', sessionId);
    }
  });

  try {
    await startPythonBackend();
    console.log('[orchid] Python backend started');
  } catch (err) {
    console.error('[orchid] Failed to start Python backend:', err);
  }

  createDashboardWindow();
});

app.on('window-all-closed', async () => {
  destroyAllSessions();
  await stopPythonBackend();
  app.quit();
});

app.on('before-quit', async () => {
  destroyAllSessions();
  await stopPythonBackend();
});
