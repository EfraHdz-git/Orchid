import { createTerminalView, disposeTerminalView, refitTerminalView } from './terminal';

const tabBar = document.getElementById('tab-bar')!;
const tabContent = document.getElementById('tab-content')!;
const newSessionBtn = document.getElementById('new-session-btn')!;

// Track active tab and terminal views
let activeTabId = 'dashboard';
const terminalViews = new Map<string, { tabEl: HTMLElement; paneEl: HTMLElement }>();

/**
 * Switch to a tab by its data-tab ID.
 */
export function switchTab(tabId: string): void {
  // Deactivate all tabs and panes
  tabBar.querySelectorAll('.tab').forEach((el) => el.classList.remove('active'));
  tabContent.querySelectorAll('.tab-pane').forEach((el) => el.classList.remove('active'));

  // Activate the target
  const tab = tabBar.querySelector(`.tab[data-tab="${tabId}"]`);
  const pane = tabContent.querySelector(`.tab-pane[data-tab="${tabId}"]`);
  if (tab) tab.classList.add('active');
  if (pane) pane.classList.add('active');

  activeTabId = tabId;

  // Re-fit terminal if switching to a session tab
  if (tabId.startsWith('session-')) {
    const sessionId = tabId.replace('session-', '');
    requestAnimationFrame(() => refitTerminalView(sessionId));
  }
}

/**
 * Add a terminal tab for an Orchid session.
 * Creates the tab element, the content pane, and initializes xterm.js inside it.
 */
export function addSessionTab(sessionId: string, sessionName: string): void {
  const tabId = `session-${sessionId}`;

  // Create tab element
  const tab = document.createElement('div');
  tab.className = 'tab';
  tab.dataset.tab = tabId;
  tab.innerHTML = `
    <span class="session-status starting"></span>
    <span class="tab-label">${escapeHtml(sessionName)}</span>
    <span class="close-btn">&times;</span>
  `;

  // Tab click -> switch
  tab.addEventListener('click', (e) => {
    const target = e.target as HTMLElement;
    if (target.classList.contains('close-btn')) {
      closeSessionTab(sessionId);
    } else {
      switchTab(tabId);
    }
  });

  // Insert before the "New Session" button
  tabBar.insertBefore(tab, newSessionBtn);

  // Create content pane
  const pane = document.createElement('div');
  pane.className = 'tab-pane';
  pane.dataset.tab = tabId;

  const termContainer = document.createElement('div');
  termContainer.className = 'terminal-container';
  termContainer.id = `terminal-${sessionId}`;
  pane.appendChild(termContainer);
  tabContent.appendChild(pane);

  // Track
  terminalViews.set(sessionId, { tabEl: tab, paneEl: pane });

  // Switch to the new tab
  switchTab(tabId);

  // Initialize xterm.js (after DOM is ready)
  requestAnimationFrame(() => {
    createTerminalView(sessionId, termContainer.id);
  });
}

/**
 * Close a session tab — destroy PTY via IPC and remove DOM elements.
 */
export async function closeSessionTab(sessionId: string): Promise<void> {
  await window.orchid.session.close(sessionId);
  removeSessionTab(sessionId);
}

/**
 * Remove tab DOM elements (called after PTY exits or user closes).
 */
export function removeSessionTab(sessionId: string): void {
  const view = terminalViews.get(sessionId);
  if (!view) return;

  disposeTerminalView(sessionId);
  view.tabEl.remove();
  view.paneEl.remove();
  terminalViews.delete(sessionId);

  // If we closed the active tab, switch to dashboard
  if (activeTabId === `session-${sessionId}`) {
    switchTab('dashboard');
  }
}

/**
 * Update the status indicator dot on a session tab.
 */
export function updateSessionTabStatus(sessionId: string, status: string, agentName?: string | null): void {
  const view = terminalViews.get(sessionId);
  if (!view) return;

  const dot = view.tabEl.querySelector('.session-status');
  if (dot) {
    dot.className = `session-status ${status}`;
  }

  // Update tab label with agent name if available
  if (agentName) {
    const label = view.tabEl.querySelector('.tab-label');
    if (label) {
      label.textContent = agentName;
    }
  }
}

// ── Init ──

// Dashboard tab click handler
const dashboardTab = tabBar.querySelector('.tab[data-tab="dashboard"]');
dashboardTab?.addEventListener('click', () => switchTab('dashboard'));

// ── Helpers ──

function escapeHtml(text: string): string {
  const div = document.createElement('div');
  div.textContent = text;
  return div.innerHTML;
}
