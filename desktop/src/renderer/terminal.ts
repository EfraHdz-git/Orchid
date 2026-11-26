import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';

interface TerminalInstance {
  terminal: Terminal;
  fitAddon: FitAddon;
  resizeObserver: ResizeObserver;
}

const instances = new Map<string, TerminalInstance>();

/**
 * Create an xterm.js terminal in the given container, wired to an Orchid session.
 */
export function createTerminalView(sessionId: string, containerId: string): void {
  const container = document.getElementById(containerId);
  if (!container) return;

  const terminal = new Terminal({
    theme: {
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
    },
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

  terminal.open(container);
  fitAddon.fit();

  // User types -> send to PTY via IPC
  terminal.onData((data) => {
    window.orchid.terminal.write(sessionId, data);
  });

  // Handle container resize
  const resizeObserver = new ResizeObserver(() => {
    fitAddon.fit();
    window.orchid.terminal.resize(sessionId, terminal.cols, terminal.rows);
  });
  resizeObserver.observe(container);

  instances.set(sessionId, { terminal, fitAddon, resizeObserver });
}

/**
 * Write PTY output data to the xterm.js instance for a session.
 */
export function writeToTerminalView(sessionId: string, data: string): void {
  instances.get(sessionId)?.terminal.write(data);
}

/**
 * Re-fit a terminal after its container becomes visible again.
 * Must be called when switching back to a terminal tab.
 */
export function refitTerminalView(sessionId: string): void {
  const instance = instances.get(sessionId);
  if (!instance) return;

  instance.fitAddon.fit();
  instance.terminal.refresh(0, instance.terminal.rows - 1);
  window.orchid.terminal.resize(sessionId, instance.terminal.cols, instance.terminal.rows);
}

/**
 * Dispose of a terminal view and clean up resources.
 */
export function disposeTerminalView(sessionId: string): void {
  const instance = instances.get(sessionId);
  if (!instance) return;

  instance.resizeObserver.disconnect();
  instance.terminal.dispose();
  instances.delete(sessionId);
}
