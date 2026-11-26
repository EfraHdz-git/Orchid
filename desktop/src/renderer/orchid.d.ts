interface OrchidSessionInfo {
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

interface OrchidAPI {
  session: {
    create(name: string, mode?: 'control' | 'background', initialInstruction?: string): Promise<OrchidSessionInfo>;
    list(): Promise<OrchidSessionInfo[]>;
    close(id: string): Promise<void>;
    focusTab(sessionId: string): void;
    onAddTab(callback: (session: OrchidSessionInfo) => void): void;
    onFocusTab(callback: (sessionId: string) => void): void;
    onTabClosed(callback: (sessionId: string) => void): void;
    reply(conversationFile: string, message: string): Promise<{ success: boolean; error?: string }>;
    onUpdated(callback: (session: OrchidSessionInfo) => void): void;
  };
  terminal: {
    write(sessionId: string, data: string): void;
    resize(sessionId: string, cols: number, rows: number): void;
    onData(callback: (sessionId: string, data: string) => void): void;
    onExit(callback: (sessionId: string, exitCode: number | null) => void): void;
  };
  backend: {
    getPort(): Promise<number>;
  };
}

declare global {
  interface Window {
    orchid: OrchidAPI;
  }
}

export {};
