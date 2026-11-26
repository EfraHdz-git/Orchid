import * as vscode from 'vscode';
import { OrchidApiClient, OrchidWsEvent } from './api-client';
import { SupervisedSession } from './types';

/**
 * Notification Manager — THE product.
 *
 * Listens for WebSocket events from the local backend. Fires VS Code notifications
 * for supervised sessions only. Orchid is a supervisor, not a chat:
 *   - approval_needed  → Approve / Reject (+ AskUserQuestion structured answer)
 *   - session_stopped  → quiet notification with the full last message
 * Everything else is ignored.
 */
export class NotificationManager {
  private seenKeys = new Set<string>();
  private supervised: Map<string, SupervisedSession>;
  private apiClient: OrchidApiClient;

  constructor(
    apiClient: OrchidApiClient,
    supervised: Map<string, SupervisedSession>,
  ) {
    this.apiClient = apiClient;
    this.supervised = supervised;

    apiClient.on('event', (event: OrchidWsEvent) => {
      this.handleEvent(event);
    });
  }

  private async handleEvent(event: OrchidWsEvent): Promise<void> {
    const t = (event as any).type;

    if (t === 'approval_needed') {
      await this.handleApprovalRequest(event as any);
      return;
    }

    if (t === 'session_stopped') {
      await this.handleSessionStopped(event as any);
      return;
    }

    if (t === 'session_stopped_by_user') {
      const name = (event as any).display_name || 'Agent';
      vscode.window.showInformationMessage(`Orchid: Stop delivered — ${name} will wind down on its next tool call.`);
      return;
    }

    // mobile_action_result is for mobile UX — local just ignores it.
  }

  /** PRIMARY control path — hook-based approval request. */
  private async handleApprovalRequest(event: {
    type: string; request_id: string; tool_name: string;
    tool_input: any; summary: string; session_id?: string;
  }): Promise<void> {
    const { request_id, tool_name, tool_input, summary } = event;

    if (tool_name === 'AskUserQuestion') {
      await this.handleAskUserQuestion(request_id, tool_input);
      return;
    }

    const message = `${tool_name}: ${summary}`;
    const action = await vscode.window.showWarningMessage(message, 'Approve', 'Reject');

    let decision = 'ask';
    let reason = '';
    if (action === 'Approve') {
      decision = 'allow';
      reason = 'Approved by user via Orchid';
    } else if (action === 'Reject') {
      decision = 'deny';
      reason = 'Rejected by user via Orchid';
    }

    await this.respondToHook(request_id, decision, reason);
  }

  /**
   * Claude finished a turn — show the full last message (preview form).
   * No action buttons: this is a read-only notification. Tap to focus the terminal.
   */
  private async handleSessionStopped(event: {
    session_id: string;
    agent_name: string;
    display_name: string;
    preview: string;
    raw_text: string;
    conversation_file: string;
  }): Promise<void> {
    const file = event.conversation_file;
    if (!file || !this.supervised.has(file)) return;

    // Dedup: one notification per (session, preview). Re-broadcasts on reconnect
    // must not re-notify.
    const dedupKey = `stopped:${file}:${event.preview}`;
    if (this.seenKeys.has(dedupKey)) return;
    this.seenKeys.add(dedupKey);
    if (this.seenKeys.size > 200) {
      const keys = Array.from(this.seenKeys);
      for (let i = 0; i < 50; i++) this.seenKeys.delete(keys[i]);
    }

    const name = event.display_name || event.agent_name || 'Agent';
    const preview = event.preview || 'Task complete.';
    const pick = await vscode.window.showInformationMessage(
      `[${name}] ${preview}`,
      'View full',
    );

    if (pick === 'View full') {
      const doc = await vscode.workspace.openTextDocument({
        content: event.raw_text || preview,
        language: 'markdown',
      });
      await vscode.window.showTextDocument(doc, { preview: true });
    }
  }

  /**
   * AskUserQuestion — forward structured question to user, post answer back
   * via the hook's `reason` field as `decision: deny` so Claude reads it as
   * feedback (doesn't also prompt in the terminal).
   */
  private async handleAskUserQuestion(requestId: string, toolInput: any): Promise<void> {
    const questions = toolInput.questions || [];
    if (!questions.length) {
      await this.respondToHook(requestId, 'ask', 'No questions in AskUserQuestion payload');
      return;
    }

    const answers: Array<{ header: string; answer: string }> = [];

    for (const q of questions) {
      const options = q.options || [];
      const multiSelect = !!q.multiSelect;

      const items: (vscode.QuickPickItem & { isCustom?: boolean })[] = options.map((opt: any) => ({
        label: opt.label || '',
        description: opt.description || '',
      }));
      if (!multiSelect) {
        items.push({ label: '$(edit) Other — type custom answer', description: '', isCustom: true });
      }

      const title = q.header ? `[Orchid] ${q.header}` : '[Orchid] Agent question';
      const placeHolder = q.question || 'Pick an option';

      if (multiSelect) {
        const picked = await vscode.window.showQuickPick(items, { title, placeHolder, canPickMany: true });
        if (!picked || picked.length === 0) {
          await this.respondToHook(requestId, 'ask', 'User dismissed Orchid question');
          return;
        }
        answers.push({ header: q.header || '', answer: picked.map(p => p.label).join(', ') });
      } else {
        const picked = await vscode.window.showQuickPick(items, { title, placeHolder });
        if (!picked) {
          await this.respondToHook(requestId, 'ask', 'User dismissed Orchid question');
          return;
        }
        if ((picked as any).isCustom) {
          const custom = await vscode.window.showInputBox({
            prompt: q.question || 'Your answer',
            placeHolder: 'Type your answer...',
          });
          if (custom === undefined) {
            await this.respondToHook(requestId, 'ask', 'User dismissed Orchid question');
            return;
          }
          answers.push({ header: q.header || '', answer: custom });
        } else {
          answers.push({ header: q.header || '', answer: picked.label });
        }
      }
    }

    const formatted = answers
      .map(a => a.header ? `${a.header}: ${a.answer}` : a.answer)
      .join(' | ');
    const reason = `User answered via Orchid — ${formatted}`;

    await this.respondToHook(requestId, 'deny', reason);
    vscode.window.showInformationMessage(`Orchid: Answered — ${formatted}`);
  }

  private async respondToHook(requestId: string, decision: string, reason: string): Promise<void> {
    await this.postToBackend('/hooks/respond', { request_id: requestId, decision, reason });
  }

  private async postToBackend(endpoint: string, payload: any): Promise<void> {
    const http = require('http');
    const port = vscode.workspace.getConfiguration('orchid').get<number>('port', 8420);
    const body = JSON.stringify(payload);
    return new Promise((resolve) => {
      const req = http.request({
        hostname: '127.0.0.1',
        port,
        path: endpoint,
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
      }, (res: any) => { res.resume(); res.on('end', () => resolve()); });
      req.on('error', () => resolve());
      req.setTimeout(5000, () => { req.destroy(); resolve(); });
      req.write(body);
      req.end();
    });
  }

  dispose(): void {
    this.seenKeys.clear();
  }
}
