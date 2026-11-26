import * as vscode from 'vscode';
import { OrchidApiClient, Agent, Conversation, ProjectConversations } from './api-client';
import type { SupervisedSession } from './types';

/**
 * Unified sidebar webview.
 *
 * Strategy: render HTML ONCE. Send data snapshots via postMessage. Let
 * JavaScript handle all UI state (toggle, search, expand/collapse) client-side.
 * This keeps the UI instant — no HTML swap, no lost clicks.
 */
export class OrchidSidebar implements vscode.WebviewViewProvider {
  private _view?: vscode.WebviewView;
  private _refreshTimer: ReturnType<typeof setInterval> | null = null;

  constructor(
    private apiClient: OrchidApiClient,
    private getSupervised: () => Map<string, SupervisedSession>,
    private onConfigureAgent: (agent: Agent) => void,
    private onStopAll: () => void,
  ) {
    // Debounced refresh on WebSocket events
    let wsTimer: ReturnType<typeof setTimeout> | null = null;
    apiClient.on('event', () => {
      if (wsTimer) return;
      wsTimer = setTimeout(() => {
        this.pushData();
        wsTimer = null;
      }, 1500);
    });
  }

  resolveWebviewView(webviewView: vscode.WebviewView): void {
    this._view = webviewView;
    webviewView.webview.options = { enableScripts: true };
    webviewView.webview.html = this.renderShell();

    webviewView.webview.onDidReceiveMessage((msg) => {
      if (msg.type === 'ready') {
        this.pushData();
      } else if (msg.type === 'refresh') {
        this.pushData();
      } else if (msg.type === 'stopAll') {
        this.onStopAll();
      } else if (msg.type === 'configure') {
        this.handleConfigure(msg.file);
      } else if (msg.type === 'toggleCloud') {
        this.handleToggleCloud(!!msg.disabled);
      }
    });

    // Periodic auto-refresh (every 10s)
    if (this._refreshTimer) clearInterval(this._refreshTimer);
    this._refreshTimer = setInterval(() => this.pushData(), 10000);

    webviewView.onDidDispose(() => {
      if (this._refreshTimer) {
        clearInterval(this._refreshTimer);
        this._refreshTimer = null;
      }
    });
  }

  async refresh(): Promise<void> {
    await this.pushData();
  }

  private async handleToggleCloud(disabled: boolean): Promise<void> {
    const result = await this.apiClient.setCloudDisabled(disabled);
    if (result) {
      const msg = disabled
        ? 'Orchid: Private mode — no cloud forwarding (mobile won\'t see events).'
        : 'Orchid: Cloud forwarding ON — mobile reconnected.';
      vscode.window.showInformationMessage(msg);
    } else {
      vscode.window.showErrorMessage('Orchid: Could not reach backend to toggle cloud.');
    }
    await this.pushData();
  }

  private async handleConfigure(file: string): Promise<void> {
    try {
      const projects = await this.apiClient.getConversations();
      for (const p of projects) {
        const c = p.conversations.find(c => c.file === file);
        if (c) {
          const sup = this.getSupervised().get(c.file);
          const agent: Agent = {
            name: sup?.agentName || c.uuid.substring(0, 8),
            conversation_file: c.file,
            session_id: c.uuid,
            task: c.goal,
            last_active: c.last_modified,
            controllable: false,
          };
          this.onConfigureAgent(agent);
          return;
        }
      }
    } catch {}
  }

  private async pushData(): Promise<void> {
    if (!this._view) return;

    let projects: ProjectConversations[] = [];
    let stats: Record<string, any> = {};
    let cloud: { configured: boolean; active: boolean; runtime_disabled: boolean } | null = null;
    let error = '';
    try {
      projects = await this.apiClient.getConversations();
      stats = await this.apiClient.getSessionStats();
      cloud = await this.apiClient.getCloudStatus();
    } catch (e: any) {
      error = e?.message || 'Failed to load';
    }

    const supervisedMap: Record<string, { customName?: string; agentName: string }> = {};
    for (const [file, s] of this.getSupervised().entries()) {
      supervisedMap[file] = { customName: s.customName, agentName: s.agentName };
    }

    this._view.webview.postMessage({
      type: 'data',
      projects,
      stats,
      supervised: supervisedMap,
      cloud,
      error,
    });
  }

  // Render the static shell (HTML + CSS + JS). All dynamic updates happen
  // via postMessage after this is set up.
  private renderShell(): string {
    return `<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<style>
  body {
    margin: 0; padding: 0;
    font-family: var(--vscode-font-family);
    color: var(--vscode-foreground);
    font-size: 13px;
    background: transparent;
  }
  .toolbar {
    display: flex; justify-content: flex-end; gap: 4px;
    padding: 6px 8px 2px;
  }
  .icon-btn {
    background: transparent; border: none;
    color: var(--vscode-descriptionForeground);
    cursor: pointer; padding: 2px 5px; font-size: 13px;
    border-radius: 3px; line-height: 1;
  }
  .icon-btn:hover {
    background: var(--vscode-list-hoverBackground);
    color: var(--vscode-foreground);
  }
  .icon-btn.danger:hover { color: var(--vscode-errorForeground); }
  .icon-btn.cloud-on { color: var(--vscode-charts-green, #3fb950); }
  .icon-btn.cloud-off { color: var(--vscode-descriptionForeground); opacity: 0.5; }
  .icon-btn.cloud-off:hover { opacity: 1; }

  .segmented {
    display: flex; margin: 4px 8px 0;
    border: 1px solid var(--vscode-button-border, var(--vscode-editorWidget-border, #444));
    border-radius: 4px; overflow: hidden;
  }
  .seg-btn {
    flex: 1; padding: 4px 8px;
    background: transparent;
    color: var(--vscode-descriptionForeground);
    border: none; font-size: 11px; font-family: inherit;
    cursor: pointer; text-align: center;
  }
  .seg-btn + .seg-btn {
    border-left: 1px solid var(--vscode-button-border, var(--vscode-editorWidget-border, #444));
  }
  .seg-btn:hover { background: var(--vscode-list-hoverBackground); }
  .seg-btn.active {
    background: var(--vscode-button-background);
    color: var(--vscode-button-foreground);
  }

  .search-wrap { padding: 6px 8px 4px; }
  .search-box {
    width: 100%; padding: 4px 8px;
    background: var(--vscode-input-background);
    color: var(--vscode-input-foreground);
    border: 1px solid var(--vscode-input-border);
    border-radius: 3px; font-size: 12px;
    font-family: inherit; box-sizing: border-box; outline: none;
  }
  .search-box:focus { border-color: var(--vscode-focusBorder); }
  .search-box::placeholder { color: var(--vscode-input-placeholderForeground); }

  .list { padding: 2px 0 8px; }

  .project { user-select: none; }
  .project-header {
    display: flex; align-items: center;
    padding: 4px 8px; cursor: pointer;
    font-size: 11px; text-transform: uppercase;
    color: var(--vscode-sideBarSectionHeader-foreground, var(--vscode-foreground));
    opacity: 0.75;
  }
  .project-header:hover { opacity: 1; background: var(--vscode-list-hoverBackground); }
  .chevron {
    display: inline-block; width: 10px; text-align: center;
    margin-right: 4px; font-size: 9px;
  }
  .project-name {
    flex: 1; font-weight: 600; letter-spacing: 0.3px;
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  }
  .project-meta { font-size: 10px; opacity: 0.6; }

  .conv {
    display: flex; align-items: center;
    padding: 4px 8px 4px 24px;
    cursor: pointer;
    border-left: 2px solid transparent;
  }
  .conv:hover { background: var(--vscode-list-hoverBackground); }
  .conv.supervised { border-left-color: var(--vscode-charts-green, #3fb950); }
  .conv.active { border-left-color: var(--vscode-charts-yellow, #d29922); }
  .conv-icon { margin-right: 6px; font-size: 11px; width: 12px; text-align: center; }
  .conv-label {
    flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
    font-size: 12px;
  }
  .conv-meta {
    margin-left: 6px; font-size: 10px;
    color: var(--vscode-descriptionForeground); white-space: nowrap;
  }

  .empty {
    padding: 30px 16px; text-align: center;
    color: var(--vscode-descriptionForeground);
    font-size: 12px;
  }
</style>
</head>
<body>

<div class="toolbar">
  <button class="icon-btn cloud-off" id="btn-cloud" title="Cloud forwarding">&#x2601;</button>
  <button class="icon-btn" id="btn-refresh" title="Refresh">&#x21bb;</button>
  <button class="icon-btn danger" id="btn-stop" title="Stop all supervision">&#x25a0;</button>
</div>

<div class="segmented">
  <button class="seg-btn" id="btn-sup" data-filter="supervised">Supervised</button>
  <button class="seg-btn active" id="btn-unsup" data-filter="unsupervised">Unsupervised</button>
</div>

<div class="search-wrap">
  <input type="text" class="search-box" id="search" placeholder="Search conversations...">
</div>

<div class="list" id="list">
  <div class="empty">Loading...</div>
</div>

<script>
(function() {
  const vscode = acquireVsCodeApi();

  // Client-side state
  let state = {
    filter: 'unsupervised',
    search: '',
    expanded: new Set(),
    projects: [],
    stats: {},
    supervised: {},
    cloud: null,
    error: '',
  };

  function renderCloudButton() {
    const btn = document.getElementById('btn-cloud');
    if (!btn) return;
    const c = state.cloud;
    btn.classList.remove('cloud-on', 'cloud-off');
    if (!c) {
      btn.classList.add('cloud-off');
      btn.title = 'Cloud status unknown';
      return;
    }
    if (!c.configured) {
      btn.classList.add('cloud-off');
      btn.title = 'Cloud not configured (set API key in Setup)';
      return;
    }
    if (c.active) {
      btn.classList.add('cloud-on');
      btn.title = 'Cloud ON — mobile sees events. Click to go private.';
    } else {
      btn.classList.add('cloud-off');
      btn.title = 'Private mode — no cloud forwarding. Click to re-enable.';
    }
  }

  const listEl = document.getElementById('list');
  const searchEl = document.getElementById('search');

  function esc(s) {
    if (!s) return '';
    return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
            .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }

  function formatAge(seconds) {
    if (seconds < 60) return seconds + 's';
    if (seconds < 3600) return Math.floor(seconds / 60) + 'm';
    if (seconds < 86400) return Math.floor(seconds / 3600) + 'h';
    return Math.floor(seconds / 86400) + 'd';
  }

  function render() {
    // Filter + search
    const filtered = [];
    const q = state.search.toLowerCase().trim();

    for (const p of state.projects) {
      let convs = p.conversations;

      if (state.filter === 'supervised') {
        convs = convs.filter(c => state.supervised[c.file]);
      } else {
        convs = convs.filter(c => !state.supervised[c.file]);
      }

      if (q) {
        convs = convs.filter(c => {
          const sup = state.supervised[c.file];
          return (c.goal || '').toLowerCase().includes(q) ||
                 (c.uuid || '').toLowerCase().includes(q) ||
                 (p.project_name || '').toLowerCase().includes(q) ||
                 (sup && sup.customName && sup.customName.toLowerCase().includes(q));
        });
      }

      if (convs.length > 0) filtered.push({ project: p, convs });
    }

    if (filtered.length === 0) {
      const msg = state.error ? 'Backend unreachable' : (q ? 'No matches' : 'No conversations');
      listEl.innerHTML = '<div class="empty">' + esc(msg) + '</div>';
      return;
    }

    // Auto-expand when single result or search active
    const autoExpand = filtered.length === 1 || q.length > 0;

    let html = '';
    for (const { project, convs } of filtered) {
      const expanded = autoExpand || state.expanded.has(project.project);
      const chevron = expanded ? '&#x25BC;' : '&#x25B6;';

      const supCount = convs.filter(c => state.supervised[c.file]).length;
      const activeCount = convs.filter(c => c.active).length;
      const metaParts = [];
      if (supCount > 0) metaParts.push(supCount + ' sup');
      if (activeCount > 0) metaParts.push(activeCount + ' active');
      if (metaParts.length === 0) metaParts.push(String(convs.length));
      const meta = metaParts.join(' · ');

      html += '<div class="project">';
      html += '<div class="project-header" data-path="' + esc(project.project) + '">';
      html += '<span class="chevron">' + chevron + '</span>';
      html += '<span class="project-name">' + esc(project.project_name || 'root') + '</span>';
      html += '<span class="project-meta">' + esc(meta) + '</span>';
      html += '</div>';

      if (expanded) {
        for (const c of convs) {
          const sup = state.supervised[c.file];
          const label = (sup && sup.customName) || (c.goal || '').substring(0, 60) || c.uuid.substring(0, 8);
          const age = formatAge(c.age_seconds);

          let icon = '&#x1F4AC;';
          let cls = '';
          let metaText = age;

          let statsTooltip = '';
          if (sup) {
            icon = '&#x1F6E1;';
            cls = 'supervised';
            const s = state.stats[c.uuid];
            if (s && (s.auto > 0 || s.escalated > 0)) {
              metaText = s.auto + 'a·' + s.escalated + 'e';
              statsTooltip = '\\n\\n' + s.auto + ' auto-approved · ' + s.escalated + ' prompted for approval';
              if (s.denied > 0) statsTooltip += ' · ' + s.denied + ' denied';
            }
          } else if (c.active) {
            icon = '&#x1F7E1;';
            cls = 'active';
            metaText = 'active · ' + age;
          }

          const tooltip = (c.goal || '') + statsTooltip;
          html += '<div class="conv ' + cls + '" data-file="' + esc(c.file) + '" title="' + esc(tooltip) + '">';
          html += '<span class="conv-icon">' + icon + '</span>';
          html += '<span class="conv-label">' + esc(label) + '</span>';
          html += '<span class="conv-meta">' + esc(metaText) + '</span>';
          html += '</div>';
        }
      }
      html += '</div>';
    }

    listEl.innerHTML = html;
  }

  // ── Events ──

  // Search
  let searchTimer;
  searchEl.addEventListener('input', () => {
    state.search = searchEl.value;
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(render, 100);
  });

  // Filter toggle
  document.querySelectorAll('.seg-btn').forEach(btn => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.seg-btn').forEach(b => b.classList.remove('active'));
      btn.classList.add('active');
      state.filter = btn.dataset.filter;
      render();
    });
  });

  // Toolbar
  document.getElementById('btn-refresh').addEventListener('click', () => {
    vscode.postMessage({ type: 'refresh' });
  });
  document.getElementById('btn-stop').addEventListener('click', () => {
    vscode.postMessage({ type: 'stopAll' });
  });
  document.getElementById('btn-cloud').addEventListener('click', () => {
    // Flip current state. If unconfigured, the click is a no-op on backend.
    const c = state.cloud || {};
    const nextDisabled = c.active ? true : false;
    vscode.postMessage({ type: 'toggleCloud', disabled: nextDisabled });
  });

  // Delegated clicks on project headers + conversations
  listEl.addEventListener('click', (e) => {
    const projHeader = e.target.closest('.project-header');
    if (projHeader) {
      const path = projHeader.dataset.path;
      if (state.expanded.has(path)) state.expanded.delete(path);
      else state.expanded.add(path);
      render();
      return;
    }
    const conv = e.target.closest('.conv');
    if (conv) {
      const file = conv.dataset.file;
      vscode.postMessage({ type: 'configure', file });
    }
  });

  // Receive data from extension
  window.addEventListener('message', (event) => {
    const msg = event.data;
    if (msg.type === 'data') {
      state.projects = msg.projects || [];
      state.stats = msg.stats || {};
      state.supervised = msg.supervised || {};
      state.cloud = msg.cloud || null;
      state.error = msg.error || '';
      renderCloudButton();
      render();
    }
  });

  // Signal ready
  vscode.postMessage({ type: 'ready' });
})();
</script>

</body>
</html>`;
  }
}
