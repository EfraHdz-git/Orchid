import '@xterm/xterm/css/xterm.css';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';

interface SessionTab {
  sessionId: string;
  name: string;
  status: string;
  tabEl: HTMLElement;
  paneEl: HTMLElement;
  terminal: Terminal;
  fitAddon: FitAddon;
  earlyData: string[];
  ready: boolean;
}

const tabs = new Map<string, SessionTab>();
let activeSessionId: string | null = null;

const tabBar = document.getElementById('sessions-tab-bar')!;
const spacer = document.getElementById('sessions-tab-bar-spacer')!;
const terminalArea = document.getElementById('terminal-area')!;
const emptyState = document.getElementById('empty-sessions')!;

const XTERM_THEME = {
  background: '#0d1117',
  foreground: '#e6edf3',
  cursor: '#e6edf3',
  cursorAccent: '#0d1117',
  selectionBackground: '#264f78',
  black: '#484f58',
  red: '#ff7b72',
  green: '#3fb950',
  yellow: '#d29922',
  blue: '#58a6ff',
  magenta: '#bc8cff',
  cyan: '#39c5cf',
  white: '#b1bac4',
  brightBlack: '#6e7681',
  brightRed: '#ffa198',
  brightGreen: '#56d364',
  brightYellow: '#e3b341',
  brightBlue: '#79c0ff',
  brightMagenta: '#d2a8ff',
  brightCyan: '#56d4dd',
  brightWhite: '#f0f6fc',
};

// ── Global window resize handler (single debounced handler for all terminals) ──

let windowResizeTimer: ReturnType<typeof setTimeout> | null = null;

window.addEventListener('resize', () => {
  if (windowResizeTimer) clearTimeout(windowResizeTimer);
  windowResizeTimer = setTimeout(() => {
    const tab = activeSessionId ? tabs.get(activeSessionId) : null;
    if (tab && tab.ready) {
      try {
        tab.fitAddon.fit();
        window.orchid.terminal.resize(tab.sessionId, tab.terminal.cols, tab.terminal.rows);
      } catch {}
    }
  }, 200);
});

// ── Tab Management ──

function addTab(sessionId: string, name: string): void {
  if (tabs.has(sessionId)) {
    switchToTab(sessionId);
    return;
  }

  emptyState.style.display = 'none';

  const tabEl = document.createElement('div');
  tabEl.className = 'session-tab';
  tabEl.dataset.session = sessionId;
  tabEl.innerHTML = `
    <span class="tab-status starting"></span>
    <span class="tab-label">${escapeHtml(name)}</span>
    <span class="tab-close">&times;</span>
  `;
  tabEl.addEventListener('click', (e) => {
    if ((e.target as HTMLElement).classList.contains('tab-close')) {
      closeTab(sessionId);
    } else {
      switchToTab(sessionId);
    }
  });
  tabBar.insertBefore(tabEl, spacer);

  const paneEl = document.createElement('div');
  paneEl.className = 'terminal-pane';
  paneEl.id = `pane-${sessionId}`;
  terminalArea.appendChild(paneEl);

  const terminal = new Terminal({
    theme: XTERM_THEME,
    fontFamily: "'Cascadia Code', 'Fira Code', 'SF Mono', Consolas, monospace",
    fontSize: 14,
    lineHeight: 1.2,
    cursorBlink: true,
    cursorStyle: 'block',
    scrollback: 10000,
    allowProposedApi: true,
  });

  const fitAddon = new FitAddon();
  terminal.loadAddon(fitAddon);
  terminal.loadAddon(new WebLinksAddon());

  // User types → PTY
  terminal.onData((data) => {
    window.orchid.terminal.write(sessionId, data);
  });

  const tab: SessionTab = {
    sessionId,
    name,
    status: 'starting',
    tabEl,
    paneEl,
    terminal,
    fitAddon,
    earlyData: [],
    ready: false,
  };

  tabs.set(sessionId, tab);
  switchToTab(sessionId);

  // Open terminal after layout settles
  requestAnimationFrame(() => {
    waitForLayout(paneEl).then(() => {
      terminal.open(paneEl);
      fitAddon.fit();
      window.orchid.terminal.resize(sessionId, terminal.cols, terminal.rows);

      for (const chunk of tab.earlyData) {
        terminal.write(chunk);
      }
      tab.earlyData = [];
      tab.ready = true;
    });
  });
}

function switchToTab(sessionId: string): void {
  tabs.forEach((t) => {
    t.tabEl.classList.remove('active');
    t.paneEl.classList.remove('active');
  });

  const tab = tabs.get(sessionId);
  if (tab) {
    tab.tabEl.classList.add('active');
    tab.paneEl.classList.add('active');
    activeSessionId = sessionId;

    // Refit after becoming visible
    if (tab.ready) {
      requestAnimationFrame(() => {
        try {
          tab.fitAddon.fit();
          window.orchid.terminal.resize(sessionId, tab.terminal.cols, tab.terminal.rows);
        } catch {}
      });
    }
  }
}

function closeTab(sessionId: string): void {
  window.orchid.session.close(sessionId);
  removeTab(sessionId);
}

function removeTab(sessionId: string): void {
  const tab = tabs.get(sessionId);
  if (!tab) return;

  tab.terminal.dispose();
  tab.tabEl.remove();
  tab.paneEl.remove();
  tabs.delete(sessionId);

  if (activeSessionId === sessionId) {
    activeSessionId = null;
    const remaining = Array.from(tabs.keys());
    if (remaining.length > 0) {
      switchToTab(remaining[remaining.length - 1]);
    } else {
      emptyState.style.display = '';
    }
  }
}

function updateTabStatus(sessionId: string, status: string, name?: string): void {
  const tab = tabs.get(sessionId);
  if (!tab) return;

  tab.status = status;
  const dot = tab.tabEl.querySelector('.tab-status');
  if (dot) dot.className = `tab-status ${status}`;

  if (name) {
    tab.name = name;
    const label = tab.tabEl.querySelector('.tab-label');
    if (label) label.textContent = name;
  }
}

// ── Helpers ──

function waitForLayout(el: HTMLElement): Promise<void> {
  return new Promise((resolve) => {
    function check() {
      if (el.offsetWidth > 0 && el.offsetHeight > 0) resolve();
      else requestAnimationFrame(check);
    }
    requestAnimationFrame(check);
  });
}

function escapeHtml(text: string): string {
  const div = document.createElement('div');
  div.textContent = text;
  return div.innerHTML;
}

// ── IPC Wiring ──

window.orchid.session.onAddTab((session) => {
  addTab(session.id, session.name);
});

window.orchid.session.onFocusTab((sessionId) => {
  if (tabs.has(sessionId)) {
    switchToTab(sessionId);
  }
});

window.orchid.session.onTabClosed((sessionId) => {
  removeTab(sessionId);
});

// PTY output → write to the correct terminal
window.orchid.terminal.onData((sessionId, data) => {
  const tab = tabs.get(sessionId);
  if (!tab) return;
  if (tab.ready) {
    tab.terminal.write(data);
  } else {
    tab.earlyData.push(data);
  }
});

window.orchid.terminal.onExit((sessionId, exitCode) => {
  updateTabStatus(sessionId, 'exited');
});

window.orchid.session.onUpdated((session) => {
  updateTabStatus(session.id, session.status, session.agentName || undefined);
});

// "+" button in tab bar → create new session
let sessionCounter = 0;
document.getElementById('sessions-new-tab-btn')!.addEventListener('click', async () => {
  sessionCounter++;
  await window.orchid.session.create(`Session ${sessionCounter}`);
});
