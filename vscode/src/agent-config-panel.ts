import * as vscode from 'vscode';
import { Agent } from './api-client';
import { SupervisedSession, ALL_TOOLS, DEFAULT_BYPASS_TOOLS, BASH_CATEGORIES, TASK_TOOLS } from './types';

export interface AgentConfigResult {
  supervised: boolean;
  customName: string;
  bypassTools: string[];
  bashCategories: string[];
}

/**
 * Open a WebView panel to configure an agent's supervision.
 * Returns a promise that resolves with the config when the user clicks Save,
 * or null if they cancel.
 */
// Single reusable panel — clicking another agent reuses the same tab
let activePanel: vscode.WebviewPanel | null = null;
let activeFile: string | null = null;

export function openAgentConfig(
  agent: Agent,
  current: SupervisedSession | null,
): Promise<AgentConfigResult | null> {
  return new Promise((resolve) => {
    const key = agent.conversation_file;

    // Same agent, panel already open → just reveal
    if (activePanel && activeFile === key) {
      activePanel.reveal(vscode.ViewColumn.Beside);
      resolve(null);
      return;
    }

    // Different agent → close the old panel (which will cancel its promise)
    if (activePanel) {
      activePanel.dispose();
      activePanel = null;
      activeFile = null;
    }

    const panel = vscode.window.createWebviewPanel(
      'orchidAgentConfig',
      `🌸 ${current?.customName || agent.name}`,
      vscode.ViewColumn.Beside,
      { enableScripts: true, retainContextWhenHidden: false },
    );
    activePanel = panel;
    activeFile = key;

    // Default: checkbox checked (user is opening config to turn it on or adjust)
    // If already supervised, reflect that state. Otherwise, default to ON since
    // the user's intent in opening this panel is to supervise.
    const isSupervised = true;
    const customName = current?.customName || '';
    const bypassTools = current?.bypassTools || DEFAULT_BYPASS_TOOLS;
    const bashCategories = (current as any)?.bashCategories || [];

    panel.webview.html = renderHtml(agent, {
      supervised: isSupervised,
      customName,
      bypassTools,
      bashCategories,
    });

    let resolved = false;
    const resolveOnce = (value: AgentConfigResult | null) => {
      if (resolved) return;
      resolved = true;
      resolve(value);
    };

    const clearActive = () => {
      if (activePanel === panel) {
        activePanel = null;
        activeFile = null;
      }
    };

    panel.webview.onDidReceiveMessage(async (msg) => {
      if (msg.type === 'save') {
        panel.title = `✓ Saved — ${current?.customName || agent.name} 🌸`;
        await new Promise(r => setTimeout(r, 600));
        resolveOnce(msg.config);
        clearActive();
        panel.dispose();
      } else if (msg.type === 'cancel') {
        resolveOnce(null);
        clearActive();
        panel.dispose();
      }
    });

    panel.onDidDispose(() => {
      clearActive();
      resolveOnce(null);
    });
  });
}

function renderHtml(agent: Agent, config: AgentConfigResult): string {
  const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  const bypassSet = new Set(config.bypassTools);

  const toolCheckboxes = ALL_TOOLS.map(tool => {
    const checked = bypassSet.has(tool) ? 'checked' : '';
    return `<label class="tool"><input type="checkbox" name="bypass" value="${tool}" ${checked}> ${tool}</label>`;
  }).join('');

  const bashSet = new Set(config.bashCategories || []);
  const bashPills = BASH_CATEGORIES.map(cat => {
    const on = bashSet.has(cat.id) ? 'on' : '';
    return `
      <button type="button" class="pill risk-${cat.risk} ${on}" data-cat="${cat.id}" onclick="togglePill(this)">
        <span class="pill-icon">${cat.icon}</span>
        <span class="pill-name">${cat.name}</span>
        <span class="pill-desc">${esc(cat.description)}</span>
      </button>`;
  }).join('');

  // Task / Subagent section — "all" is on only when every task tool is in the bypass set
  const taskAll = TASK_TOOLS.every(t => bypassSet.has(t.id));
  const taskPills = TASK_TOOLS.map(t => {
    const on = bypassSet.has(t.id) ? 'on' : '';
    return `
      <button type="button" class="pill task-pill risk-${t.risk} ${on}" data-tool="${t.id}" onclick="togglePill(this)">
        <span class="pill-name">${t.label}</span>
        <span class="pill-desc">${esc(t.description)}</span>
      </button>`;
  }).join('');

  return `<!DOCTYPE html>
<html>
<head>
<style>
  body {
    font-family: var(--vscode-font-family);
    color: var(--vscode-foreground);
    padding: 20px;
    max-width: 600px;
    background: var(--vscode-editor-background);
  }
  h1 { font-size: 18px; margin: 0 0 4px; }
  .subtitle {
    color: var(--vscode-descriptionForeground);
    font-size: 12px;
    margin-bottom: 8px;
  }
  .last-message {
    margin-bottom: 20px;
    padding: 8px 10px;
    background: var(--vscode-editorWidget-background);
    border-left: 3px solid var(--vscode-charts-yellow, #d29922);
    border-radius: 2px;
    font-size: 12px;
    line-height: 1.4;
    max-height: 80px;
    overflow: hidden;
    text-overflow: ellipsis;
    display: -webkit-box;
    -webkit-line-clamp: 3;
    -webkit-box-orient: vertical;
  }
  .last-message-label {
    display: block;
    font-size: 10px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.5px;
    color: var(--vscode-descriptionForeground);
    margin-bottom: 4px;
  }
  .last-message-text { color: var(--vscode-foreground); }
  .section { margin-bottom: 20px; }
  .section-label { font-weight: 600; font-size: 13px; margin-bottom: 6px; display: block; }
  .hint { font-size: 11px; color: var(--vscode-descriptionForeground); margin-top: 2px; }
  input[type="text"], textarea {
    width: 100%;
    padding: 6px 8px;
    background: var(--vscode-input-background);
    color: var(--vscode-input-foreground);
    border: 1px solid var(--vscode-input-border);
    border-radius: 3px;
    font-family: inherit;
    font-size: 13px;
    box-sizing: border-box;
  }
  textarea { min-height: 80px; resize: vertical; }
  .toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px;
    background: var(--vscode-editorWidget-background);
    border-radius: 4px;
    margin-bottom: 20px;
  }
  .toggle input { width: 16px; height: 16px; }
  .toggle-label { font-weight: 600; }
  .tools-grid {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 6px;
    padding: 10px;
    background: var(--vscode-editorWidget-background);
    border-radius: 4px;
  }
  .tool {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    cursor: pointer;
  }
  .tool input { margin: 0; }

  /* Bash category pills */
  .pills-grid {
    display: grid;
    grid-template-columns: repeat(2, 1fr);
    gap: 6px;
    margin-top: 8px;
  }
  .pill {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    padding: 8px 10px;
    background: var(--vscode-editorWidget-background);
    color: var(--vscode-descriptionForeground);
    border: 1px solid var(--vscode-editorWidget-border, #444);
    border-radius: 6px;
    cursor: pointer;
    font-size: 11px;
    text-align: left;
    transition: all 0.1s;
  }
  .pill:hover {
    background: var(--vscode-list-hoverBackground);
    color: var(--vscode-foreground);
  }
  .pill.on {
    background: rgba(63,185,80,0.15);
    border-color: var(--vscode-charts-green, #3fb950);
    color: var(--vscode-foreground);
  }
  .pill.on.risk-medium {
    background: rgba(210,153,34,0.15);
    border-color: var(--vscode-charts-yellow, #d29922);
  }
  .pill.on.risk-high {
    background: rgba(248,81,73,0.15);
    border-color: var(--vscode-errorForeground, #f85149);
  }
  .pill-icon { font-size: 14px; margin-bottom: 2px; }
  .pill-name { font-weight: 600; font-size: 12px; }
  .pill-desc {
    font-size: 10px;
    color: var(--vscode-descriptionForeground);
    margin-top: 2px;
  }

  /* Bash section dedicated styles */
  .bash-section {
    border: 1px solid var(--vscode-editorWidget-border, #444);
    border-radius: 6px;
    padding: 12px;
    margin-bottom: 20px;
  }
  .bash-toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 600;
    font-size: 13px;
    cursor: pointer;
    margin-bottom: 10px;
  }
  .bash-toggle input { width: 16px; height: 16px; }
  .bash-banner {
    padding: 10px 12px;
    border-radius: 4px;
    font-size: 12px;
    line-height: 1.4;
    margin-bottom: 10px;
  }
  .bash-banner.danger {
    background: rgba(248,81,73,0.12);
    border-left: 3px solid var(--vscode-errorForeground, #f85149);
    color: var(--vscode-foreground);
  }
  .bash-banner.info {
    background: var(--vscode-editorWidget-background);
    border-left: 3px solid var(--vscode-charts-yellow, #d29922);
    color: var(--vscode-foreground);
  }
  .bash-banner code {
    background: rgba(255,255,255,0.08);
    padding: 1px 4px;
    border-radius: 2px;
    font-size: 11px;
  }
  .bash-banner strong { display: block; margin-bottom: 4px; }
  .bash-categories-hidden { display: none; }

  .actions {
    display: flex;
    gap: 8px;
    justify-content: flex-end;
    margin-top: 20px;
    padding-top: 20px;
    border-top: 1px solid var(--vscode-editorWidget-border);
  }
  button {
    padding: 6px 14px;
    border: none;
    border-radius: 3px;
    cursor: pointer;
    font-size: 13px;
    font-family: inherit;
  }
  .save {
    background: var(--vscode-button-background);
    color: var(--vscode-button-foreground);
  }
  .save:hover { background: var(--vscode-button-hoverBackground); }
  .cancel {
    background: transparent;
    color: var(--vscode-foreground);
    border: 1px solid var(--vscode-button-border, var(--vscode-contrastBorder, #444));
  }
  .template {
    flex: 1;
    padding: 8px 12px;
    background: var(--vscode-editorWidget-background);
    color: var(--vscode-foreground);
    border: 1px solid var(--vscode-editorWidget-border, #444);
    border-radius: 4px;
    cursor: pointer;
    font-size: 12px;
  }
  .template:hover { background: var(--vscode-list-hoverBackground); }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .chip {
    display: inline-block;
    padding: 4px 10px;
    background: var(--vscode-editorWidget-background);
    border: 1px solid var(--vscode-editorWidget-border, #444);
    border-radius: 12px;
    font-size: 11px;
    cursor: pointer;
    transition: all 0.15s;
  }
  .chip:hover { background: var(--vscode-list-hoverBackground); border-color: var(--vscode-focusBorder); }
  .chip.added { background: var(--vscode-button-background); color: var(--vscode-button-foreground); border-color: transparent; }
</style>
</head>
<body>
<h1>Configure Agent</h1>
<div class="subtitle">Session ID: <code>${esc(agent.name)}</code></div>
${agent.task ? `
<div class="last-message">
  <span class="last-message-label">Last message in conversation</span>
  <span class="last-message-text">${esc(agent.task)}</span>
</div>
` : ''}

<div class="toggle">
  <input type="checkbox" id="supervised" ${config.supervised ? 'checked' : ''}>
  <label for="supervised" class="toggle-label">Supervise this agent</label>
</div>

<div class="section">
  <label class="section-label" for="customName">Custom name (optional)</label>
  <input type="text" id="customName" value="${esc(config.customName || '')}" placeholder="e.g. Frontend, Trading API">
  <div class="hint">Override the auto-assigned name (${esc(agent.name)})</div>
</div>

<div class="section">
  <label class="section-label">Quick Setup</label>
  <div style="display:flex; gap:6px; margin-bottom:12px;">
    <button class="template" onclick="applyTemplate('strict')">🔒 Strict</button>
    <button class="template" onclick="applyTemplate('balanced')">⚖️ Balanced</button>
    <button class="template" onclick="applyTemplate('loose')">🚀 Loose</button>
  </div>
</div>

<div class="section">
  <label class="section-label">Auto-approve tools (bypass notifications)</label>
  <div class="tools-grid">${toolCheckboxes}</div>
  <div class="hint">Checked tools pass through without asking. Unchecked tools trigger Orchid notifications.</div>
</div>

<div class="bash-section">
  <label class="bash-toggle" for="bash-all">
    <input type="checkbox" id="bash-all" ${bypassSet.has('Bash') ? 'checked' : ''} onchange="onBashToggle()">
    Auto-approve ALL bash commands (unsafe)
  </label>

  <div id="bash-banner-on" class="bash-banner danger" style="${bypassSet.has('Bash') ? '' : 'display:none;'}">
    <strong>⚠ ALL bash commands will auto-approve</strong>
    This includes <code>rm -rf</code>, <code>sudo</code>, <code>ssh</code>, <code>scp</code>, piped install scripts
    (<code>curl ... | sh</code>), <code>chmod -R 777</code>, <code>dd</code>, <code>mkfs</code>.
    The safety net is bypassed. Use only in trusted or sandboxed environments.
  </div>

  <div id="bash-banner-off" class="bash-banner info" style="${bypassSet.has('Bash') ? 'display:none;' : ''}">
    <strong>Select categories to auto-approve</strong>
    Only commands matching the selected pills below pass through silently.
    Dangerous commands (<code>rm</code>, <code>sudo</code>, <code>ssh</code>, <code>| sh</code>) always escalate
    UNLESS you select the <strong>Dangerous</strong> category.
  </div>

  <div id="bash-pills-wrap" class="${bypassSet.has('Bash') ? 'bash-categories-hidden' : ''}">
    <div class="pills-grid">${bashPills}</div>
    <div style="display:flex; gap:6px; margin-top:8px;">
      <button type="button" class="template" onclick="clearPills()">Clear all</button>
      <button type="button" class="template" onclick="selectSafePills()">Select safe defaults</button>
    </div>
  </div>
</div>

<div class="bash-section">
  <label class="bash-toggle" for="task-all">
    <input type="checkbox" id="task-all" ${taskAll ? 'checked' : ''} onchange="onTaskToggle()">
    Auto-approve ALL subagent tools
  </label>

  <div id="task-banner-on" class="bash-banner danger" style="${taskAll ? '' : 'display:none;'}">
    <strong>⚠ All subagent tools will auto-approve</strong>
    Spawning subagents (<code>Task</code>), stopping them (<code>TaskStop</code>), reading their
    output (<code>TaskOutput</code>), and watching background events (<code>Monitor</code>) will
    pass through without notification. Subagents inherit this config automatically.
  </div>

  <div id="task-banner-off" class="bash-banner info" style="${taskAll ? 'display:none;' : ''}">
    <strong>Pick which subagent tools to auto-approve</strong>
    Unselected tools will trigger an approval notification. Spawning subagents
    (<code>Task</code>) has the widest blast radius — a single call can run many tools
    autonomously, so leave it off unless you trust the prompt.
  </div>

  <div id="task-pills-wrap" class="${taskAll ? 'bash-categories-hidden' : ''}">
    <div class="pills-grid">${taskPills}</div>
    <div style="display:flex; gap:6px; margin-top:8px;">
      <button type="button" class="template" onclick="clearTaskPills()">Clear all</button>
      <button type="button" class="template" onclick="selectSafeTaskPills()">Select safe defaults</button>
    </div>
  </div>
</div>

<div class="actions">
  <button class="cancel" onclick="cancel()">Cancel</button>
  <button class="save" onclick="save()">Save</button>
</div>

<script>
  const vscode = acquireVsCodeApi();

  function togglePill(el) {
    el.classList.toggle('on');
  }

  function clearPills() {
    // Bash-only — task pills share the .pill class but must not be cleared from here
    document.querySelectorAll('.pill.on[data-cat]').forEach(p => p.classList.remove('on'));
  }

  function selectSafePills() {
    clearPills();
    const safe = ['navigate', 'git-read', 'package-read', 'build-test', 'docker-read'];
    for (const id of safe) {
      const el = document.querySelector('.pill[data-cat="' + id + '"]');
      if (el) el.classList.add('on');
    }
  }

  function onBashToggle() {
    const checked = document.getElementById('bash-all').checked;
    document.getElementById('bash-banner-on').style.display = checked ? '' : 'none';
    document.getElementById('bash-banner-off').style.display = checked ? 'none' : '';
    const wrap = document.getElementById('bash-pills-wrap');
    if (checked) wrap.classList.add('bash-categories-hidden');
    else wrap.classList.remove('bash-categories-hidden');
  }

  function onTaskToggle() {
    const checked = document.getElementById('task-all').checked;
    document.getElementById('task-banner-on').style.display = checked ? '' : 'none';
    document.getElementById('task-banner-off').style.display = checked ? 'none' : '';
    const wrap = document.getElementById('task-pills-wrap');
    if (checked) wrap.classList.add('bash-categories-hidden');
    else wrap.classList.remove('bash-categories-hidden');
  }

  function clearTaskPills() {
    document.querySelectorAll('.task-pill.on').forEach(p => p.classList.remove('on'));
  }

  function selectSafeTaskPills() {
    clearTaskPills();
    document.querySelectorAll('.task-pill.risk-safe').forEach(p => p.classList.add('on'));
  }

  function save() {
    const supervised = document.getElementById('supervised').checked;
    const customName = document.getElementById('customName').value.trim();
    const bypassTools = Array.from(document.querySelectorAll('input[name="bypass"]:checked')).map(el => el.value);
    // Add "Bash" pseudo-tool to bypassTools if the dedicated checkbox is on
    if (document.getElementById('bash-all').checked) {
      bypassTools.push('Bash');
    }
    // Subagent tools: "all" checkbox adds every task tool; otherwise add selected pills
    if (document.getElementById('task-all').checked) {
      document.querySelectorAll('.task-pill').forEach(el => bypassTools.push(el.dataset.tool));
    } else {
      document.querySelectorAll('.task-pill.on').forEach(el => bypassTools.push(el.dataset.tool));
    }
    // bashCategories comes only from bash pills, not task pills (same class)
    const bashCategories = Array.from(document.querySelectorAll('.pill.on'))
      .filter(el => !el.classList.contains('task-pill'))
      .map(el => el.dataset.cat);
    vscode.postMessage({ type: 'save', config: { supervised, customName, bypassTools, bashCategories } });
  }

  function cancel() {
    vscode.postMessage({ type: 'cancel' });
  }

  function applyTemplate(name) {
    const bypass = document.querySelectorAll('input[name="bypass"]');
    if (name === 'strict') {
      // Only auto-approve Read and search tools
      bypass.forEach(cb => {
        cb.checked = ['Read', 'Glob', 'Grep', 'LS', 'ListDir'].includes(cb.value);
      });
    } else if (name === 'balanced') {
      // Auto-approve read + edit, escalate bash/web/dangerous
      bypass.forEach(cb => {
        cb.checked = ['Read', 'Glob', 'Grep', 'LS', 'ListDir', 'Edit', 'Write'].includes(cb.value);
      });
    } else if (name === 'loose') {
      // Auto-approve almost everything, only escalate Bash + security
      bypass.forEach(cb => {
        cb.checked = cb.value !== 'Bash';
      });
    }
  }
</script>
</body>
</html>`;
}
