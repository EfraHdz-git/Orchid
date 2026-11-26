import { contextBridge, ipcRenderer } from 'electron';

export interface OrchidSessionInfo {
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

contextBridge.exposeInMainWorld('orchid', {
  session: {
    create: (name: string, mode: 'control' | 'background' = 'control', initialInstruction?: string): Promise<OrchidSessionInfo> =>
      ipcRenderer.invoke('session:create', name, mode, initialInstruction),
    list: (): Promise<OrchidSessionInfo[]> =>
      ipcRenderer.invoke('session:list'),
    close: (id: string): Promise<void> =>
      ipcRenderer.invoke('session:close', id),
    focusTab: (sessionId: string): void => {
      ipcRenderer.send('sessions:focus-tab', sessionId);
    },
    onAddTab: (callback: (session: OrchidSessionInfo) => void) => {
      ipcRenderer.on('session:add-tab', (_event, session) => callback(session));
    },
    onFocusTab: (callback: (sessionId: string) => void) => {
      ipcRenderer.on('session:focus-tab', (_event, sessionId) => callback(sessionId));
    },
    onTabClosed: (callback: (sessionId: string) => void) => {
      ipcRenderer.on('session:tab-closed', (_event, sessionId) => callback(sessionId));
    },
    reply: (conversationFile: string, message: string): Promise<{ success: boolean; error?: string }> =>
      ipcRenderer.invoke('session:reply', { conversationFile, message }),
    onUpdated: (callback: (session: OrchidSessionInfo) => void) => {
      ipcRenderer.on('session:updated', (_event, session) => callback(session));
    },
  },
  terminal: {
    write: (sessionId: string, data: string): void => {
      ipcRenderer.send('terminal:input', { id: sessionId, data });
    },
    resize: (sessionId: string, cols: number, rows: number): void => {
      ipcRenderer.send('terminal:resize', { id: sessionId, cols, rows });
    },
    onData: (callback: (sessionId: string, data: string) => void) => {
      ipcRenderer.on('terminal:data', (_event, { id, data }) => callback(id, data));
    },
    onExit: (callback: (sessionId: string, exitCode: number | null) => void) => {
      ipcRenderer.on('terminal:exit', (_event, { id, exitCode }) => callback(id, exitCode));
    },
  },
  backend: {
    getPort: (): Promise<number> => ipcRenderer.invoke('backend:port'),
  },
});
