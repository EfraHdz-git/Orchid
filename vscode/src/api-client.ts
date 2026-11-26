import * as http from 'http';
import * as vscode from 'vscode';
import { EventEmitter } from 'events';

// ── Types ──

export interface Agent {
  name: string;
  conversation_file: string;
  session_id: string;
  task: string;
  last_active: string;
  controllable: boolean;
}

export interface Conversation {
  uuid: string;
  file: string;
  goal: string;
  last_modified: string;
  age_seconds: number;
  active: boolean;
  size_bytes: number;
}

export interface ProjectConversations {
  project: string;
  project_name: string;
  hash: string;
  conversations: Conversation[];
  active_count: number;
}

export interface Decision {
  index: number;
  agent_name: string;
  summary: string;
  event_type: string;
  session_id: string;
  age_seconds: number;
}

export interface OrchidWsEvent {
  type: string;
  event_type?: string;
  agent?: string;
  summary?: string;
  priority?: string;
  speak?: boolean;
  supervision_action?: string;
  supervision_reason?: string;
  session_id?: string;
  timestamp?: string;
}

// ── API Client ──

export class OrchidApiClient extends EventEmitter {
  private port: number;
  private ws: WebSocket | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private connected = false;

  constructor() {
    super();
    this.port = vscode.workspace.getConfiguration('orchid').get<number>('port', 8420);
  }

  get baseUrl(): string {
    return `http://127.0.0.1:${this.port}`;
  }

  // ── WebSocket ──

  connectWebSocket(): void {
    const url = `ws://127.0.0.1:${this.port}/ws`;
    try {
      this.ws = new WebSocket(url);

      this.ws.onopen = () => {
        this.connected = true;
        this.emit('connectionChange', true);
      };

      this.ws.onclose = () => {
        this.connected = false;
        this.emit('connectionChange', false);
        this.ws = null;
        // Auto-reconnect after 3s
        this.reconnectTimer = setTimeout(() => this.connectWebSocket(), 3000);
      };

      this.ws.onerror = () => {
        // onclose will fire after this
      };

      this.ws.onmessage = (msg) => {
        try {
          const data: OrchidWsEvent = JSON.parse(msg.data.toString());
          this.emit('event', data);
        } catch {}
      };
    } catch {
      this.reconnectTimer = setTimeout(() => this.connectWebSocket(), 3000);
    }
  }

  disconnectWebSocket(): void {
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.ws) {
      this.ws.close();
      this.ws = null;
    }
    this.connected = false;
  }

  isConnected(): boolean {
    return this.connected;
  }

  // ── HTTP ──

  async getAgents(): Promise<Agent[]> {
    const data = await this.fetch('/api/agents');
    return data?.agents || [];
  }

  async getConversations(sinceHours?: number): Promise<ProjectConversations[]> {
    const hours = sinceHours ?? vscode.workspace.getConfiguration('orchid').get<number>('conversationsWindowHours', 168);
    const data = await this.fetch(`/api/conversations?since_hours=${hours}`);
    return data?.projects || [];
  }

  async getSessionStats(): Promise<Record<string, { auto: number; escalated: number; denied: number }>> {
    const data = await this.fetch('/api/session-stats');
    return data?.stats || {};
  }

  async getDecisions(): Promise<Decision[]> {
    const data = await this.fetch('/api/decisions');
    return data?.decisions || [];
  }

  async approveDecision(index: number, response: string = 'yes'): Promise<void> {
    await this.post(`/api/decisions/${index}/approve?response=${encodeURIComponent(response)}`);
  }

  async rejectDecision(index: number, response: string = 'no'): Promise<void> {
    await this.post(`/api/decisions/${index}/reject?response=${encodeURIComponent(response)}`);
  }

  async getStatus(): Promise<any> {
    return this.fetch('/api/status');
  }

  async getCloudStatus(): Promise<{ configured: boolean; active: boolean; runtime_disabled: boolean } | null> {
    return this.fetch('/api/cloud-status');
  }

  async setCloudDisabled(disabled: boolean): Promise<{ active: boolean } | null> {
    return this.postJson('/api/cloud-toggle', { disabled });
  }

  // ── HTTP helpers ──

  private fetch(endpoint: string): Promise<any> {
    return new Promise((resolve) => {
      const req = http.get(`${this.baseUrl}${endpoint}`, (res) => {
        let body = '';
        res.on('data', (chunk) => { body += chunk; });
        res.on('end', () => {
          try { resolve(JSON.parse(body)); }
          catch { resolve(null); }
        });
      });
      req.on('error', () => resolve(null));
      req.setTimeout(5000, () => { req.destroy(); resolve(null); });
    });
  }

  private postJson(endpoint: string, payload: any): Promise<any> {
    return new Promise((resolve) => {
      const url = new URL(`${this.baseUrl}${endpoint}`);
      const body = JSON.stringify(payload);
      const req = http.request({
        hostname: url.hostname,
        port: url.port,
        path: url.pathname + url.search,
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body) },
      }, (res) => {
        let buf = '';
        res.on('data', (chunk) => { buf += chunk; });
        res.on('end', () => {
          try { resolve(JSON.parse(buf)); } catch { resolve(null); }
        });
      });
      req.on('error', () => resolve(null));
      req.setTimeout(5000, () => { req.destroy(); resolve(null); });
      req.write(body);
      req.end();
    });
  }

  private post(endpoint: string): Promise<any> {
    return new Promise((resolve) => {
      const url = new URL(`${this.baseUrl}${endpoint}`);
      const req = http.request({
        hostname: url.hostname,
        port: url.port,
        path: url.pathname + url.search,
        method: 'POST',
      }, (res) => {
        let body = '';
        res.on('data', (chunk) => { body += chunk; });
        res.on('end', () => {
          try { resolve(JSON.parse(body)); }
          catch { resolve(null); }
        });
      });
      req.on('error', () => resolve(null));
      req.setTimeout(5000, () => { req.destroy(); resolve(null); });
      req.end();
    });
  }
}
