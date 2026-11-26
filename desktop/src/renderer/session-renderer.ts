import '@xterm/xterm/css/xterm.css';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';

let sessionId: string | null = null;
let terminal: Terminal | null = null;
let fitAddon: FitAddon | null = null;

// Buffer PTY data that arrives before xterm is ready
let earlyData: string[] = [];
let terminalReady = false;

async function init(): Promise<void> {
  // Get the session ID assigned to this window
  sessionId = await window.orchid.session.getWindowSessionId();
  if (!sessionId) {
    document.getElementById('session-title')!.textContent = 'Error: no session assigned';
    return;
  }

  // Start buffering PTY output immediately
  window.orchid.terminal.onData((id, data) => {
    if (id !== sessionId) return;
    if (terminalReady && terminal) {
      terminal.write(data);
    } else {
      earlyData.push(data);
    }
  });

  // Wait for the window layout to stabilize before opening xterm
  await waitForLayout();

  const host = document.getElementById('terminal-host')!;

  terminal = new Terminal({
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

  fitAddon = new FitAddon();
  terminal.loadAddon(fitAddon);
  terminal.loadAddon(new WebLinksAddon());

  terminal.open(host);
  fitAddon.fit();

  // Sync PTY to match xterm's actual size
  window.orchid.terminal.resize(sessionId, terminal.cols, terminal.rows);

  // Flush buffered data, then mark ready
  for (const chunk of earlyData) {
    terminal.write(chunk);
  }
  earlyData = [];
  terminalReady = true;

  // User types -> PTY
  terminal.onData((data) => {
    window.orchid.terminal.write(sessionId!, data);
  });

  // Resize
  const resizeObserver = new ResizeObserver(() => {
    fitAddon!.fit();
    window.orchid.terminal.resize(sessionId!, terminal!.cols, terminal!.rows);
  });
  resizeObserver.observe(host);

  // Session state updates
  window.orchid.session.onUpdated((session) => {
    if (session.id !== sessionId) return;

    const dot = document.getElementById('status-dot')!;
    dot.className = `session-status-dot ${session.status}`;

    const title = document.getElementById('session-title')!;
    title.textContent = session.agentName || session.name;

    const info = document.getElementById('session-info')!;
    if (session.jsonlFile) {
      info.textContent = 'JSONL linked';
    }
    if (session.status === 'exited') {
      info.textContent = `Exited (${session.exitCode ?? '?'})`;
    }

    document.title = `Orchid — ${session.agentName || session.name}`;
  });

  // Terminal exit
  window.orchid.terminal.onExit((id, exitCode) => {
    if (id !== sessionId) return;
    const dot = document.getElementById('status-dot')!;
    dot.className = 'session-status-dot exited';
    document.getElementById('session-info')!.textContent = `Exited (${exitCode ?? '?'})`;
  });
}

/**
 * Wait for the window layout to be stable.
 * The terminal host needs a real size before xterm can measure fonts and fit.
 */
function waitForLayout(): Promise<void> {
  return new Promise((resolve) => {
    const host = document.getElementById('terminal-host')!;

    function check() {
      if (host.offsetWidth > 0 && host.offsetHeight > 0) {
        resolve();
      } else {
        requestAnimationFrame(check);
      }
    }

    // Give the window a frame to finish rendering
    requestAnimationFrame(check);
  });
}

init();
