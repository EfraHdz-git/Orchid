/**
 * Persists window position and size across restarts.
 * Saves to ~/.orchid/window-state.json
 */

import * as fs from 'fs';
import * as path from 'path';
import * as os from 'os';
import { BrowserWindow } from 'electron';

interface WindowBounds {
  x: number;
  y: number;
  width: number;
  height: number;
}

interface WindowStateData {
  [windowName: string]: WindowBounds;
}

const STATE_DIR = path.join(os.homedir(), '.orchid');
const STATE_FILE = path.join(STATE_DIR, 'window-state.json');

function readState(): WindowStateData {
  try {
    if (fs.existsSync(STATE_FILE)) {
      return JSON.parse(fs.readFileSync(STATE_FILE, 'utf-8'));
    }
  } catch {}
  return {};
}

function writeState(data: WindowStateData): void {
  try {
    if (!fs.existsSync(STATE_DIR)) {
      fs.mkdirSync(STATE_DIR, { recursive: true });
    }
    fs.writeFileSync(STATE_FILE, JSON.stringify(data, null, 2));
  } catch {}
}

export function getSavedBounds(windowName: string, defaults: WindowBounds): WindowBounds {
  const state = readState();
  return state[windowName] || defaults;
}

export function trackWindowState(windowName: string, win: BrowserWindow): void {
  const save = () => {
    if (win.isDestroyed()) return;
    const bounds = win.getBounds();
    const state = readState();
    state[windowName] = bounds;
    writeState(state);
  };

  win.on('resize', save);
  win.on('move', save);
  win.on('close', save);
}
