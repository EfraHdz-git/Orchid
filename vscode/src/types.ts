export interface SupervisedSession {
  agentName: string;
  customName?: string;
  conversationFile: string;
  bypassTools: string[]; // Tool names to auto-allow (e.g., ['Read', 'Grep'])
  bashCategories?: string[]; // Bash command category IDs to auto-allow
}

// Bash command categories — each group auto-approves commands matching ANY of its patterns.
// Patterns are matched against the start of the command (after trimming whitespace).
export interface BashCategory {
  id: string;
  name: string;
  description: string;
  icon: string;
  risk: 'safe' | 'medium' | 'high';
  patterns: string[]; // command prefixes to match (e.g. "cd ", "ls", "git status")
}

export const BASH_CATEGORIES: BashCategory[] = [
  {
    id: 'navigate',
    name: 'Navigate & inspect',
    description: 'cd, ls, pwd, cat, echo',
    icon: '📁',
    risk: 'safe',
    patterns: ['cd ', 'cd\n', 'cd$', 'ls', 'pwd', 'echo ', 'cat ', 'which ', 'whoami', 'date', 'hostname', 'env', 'head ', 'tail ', 'wc '],
  },
  {
    id: 'git-read',
    name: 'Git (read-only)',
    description: 'status, diff, log, branch',
    icon: '🔍',
    risk: 'safe',
    patterns: ['git status', 'git diff', 'git log', 'git branch', 'git show', 'git remote', 'git stash list', 'git blame', 'git rev-parse', 'git ls-files', 'git config --get'],
  },
  {
    id: 'git-write',
    name: 'Git (write)',
    description: 'commit, push, pull, merge',
    icon: '📝',
    risk: 'medium',
    patterns: ['git add', 'git commit', 'git pull', 'git fetch', 'git checkout', 'git stash', 'git merge', 'git rebase', 'git cherry-pick', 'git tag', 'git reset'],
  },
  {
    id: 'git-push',
    name: 'Git push',
    description: 'push, force-push',
    icon: '🚀',
    risk: 'high',
    patterns: ['git push'],
  },
  {
    id: 'package-read',
    name: 'Package info',
    description: 'npm list, pip show, yarn info',
    icon: '📦',
    risk: 'safe',
    patterns: ['npm list', 'npm ls', 'npm info', 'npm view', 'pip list', 'pip show', 'pip freeze', 'yarn list', 'yarn info', 'pnpm list', 'cargo show'],
  },
  {
    id: 'package-install',
    name: 'Package install',
    description: 'npm install, pip install, yarn add',
    icon: '⬇',
    risk: 'medium',
    patterns: ['npm install', 'npm i ', 'npm ci', 'yarn add', 'yarn install', 'pnpm install', 'pip install', 'pip3 install', 'cargo add', 'cargo install', 'go get', 'go install'],
  },
  {
    id: 'build-test',
    name: 'Build & test',
    description: 'npm run, make, pytest, jest',
    icon: '🔨',
    risk: 'safe',
    patterns: ['npm test', 'npm run', 'yarn test', 'yarn run', 'pnpm run', 'pytest', 'jest', 'mocha', 'vitest', 'make ', 'make\n', 'make$', 'cargo build', 'cargo test', 'go build', 'go test', 'dotnet build', 'dotnet test', 'python -m pytest'],
  },
  {
    id: 'file-safe',
    name: 'File ops (safe)',
    description: 'cp, mv, mkdir, touch',
    icon: '📄',
    risk: 'medium',
    patterns: ['cp ', 'mv ', 'mkdir', 'touch ', 'ln -s'],
  },
  {
    id: 'network-read',
    name: 'Network (read)',
    description: 'curl, wget, ping, nslookup',
    icon: '🌐',
    risk: 'medium',
    patterns: ['curl ', 'wget ', 'ping ', 'nslookup ', 'dig ', 'host ', 'traceroute'],
  },
  {
    id: 'process',
    name: 'Process info',
    description: 'ps, kill, top, netstat',
    icon: '⚙',
    risk: 'medium',
    patterns: ['ps ', 'ps\n', 'ps$', 'top', 'netstat', 'lsof', 'kill '],
  },
  {
    id: 'docker-read',
    name: 'Docker (read)',
    description: 'ps, images, logs, inspect',
    icon: '🐳',
    risk: 'safe',
    patterns: ['docker ps', 'docker images', 'docker logs', 'docker inspect', 'docker stats', 'docker version'],
  },
  {
    id: 'docker-run',
    name: 'Docker (run)',
    description: 'run, build, exec, compose',
    icon: '🐳',
    risk: 'medium',
    patterns: ['docker run', 'docker build', 'docker exec', 'docker-compose', 'docker compose'],
  },
  {
    id: 'dangerous',
    name: 'Dangerous (override safety net)',
    description: 'rm, sudo, ssh, scp, dd, chmod -R 777',
    icon: '⚠',
    risk: 'high',
    patterns: ['rm ', 'rm\n', 'sudo ', 'ssh ', 'scp ', 'rsync ', 'dd ', 'mkfs ', 'chmod -R 777', 'chown -R '],
  },
];

// Bash commands that are ALWAYS escalated regardless of category selection.
// These match anywhere in the command (not just the start).
export const BASH_ALWAYS_ESCALATE_PATTERNS = [
  'rm -rf', 'rm -fr',      // destructive deletes
  'sudo',                   // privilege escalation
  'ssh',                    // remote shell
  'scp',                    // remote copy
  'dd if=', 'dd of=',       // disk manipulation
  'mkfs',                   // format filesystem
  '> /dev/', '>/dev/',      // overwrite devices
  ':(){ :|:', 'fork bomb',  // fork bombs
  'curl | sh', 'curl | bash', 'wget | sh', 'wget | bash',
  '| sudo',
  'chmod -R 777',
  'chown -R',
];

// Tools that are always safe to auto-approve (no side effects)
export const DEFAULT_BYPASS_TOOLS = [
  'Read', 'Glob', 'Grep', 'LS', 'ListDir',
  'TodoWrite',
  'BashOutput',
  'KillBash',
];

// Tools that are checkable in the config panel's general tools grid.
// Excluded:
//   - Bash → its own dedicated section with category pills
//   - Task / TaskOutput / TaskStop / Monitor → dedicated Subagent section
//   - AskUserQuestion → always routes through Orchid's question UI (remote-user feature)
//   - TodoWrite / BashOutput / KillBash / ToolSearch / EnterPlanMode / ExitPlanMode
//     → hardcoded ALWAYS_SAFE on the backend, toggle would have no effect
export const ALL_TOOLS = [
  // Read-only
  'Read', 'Glob', 'Grep', 'LS',
  // File modification
  'Write', 'Edit', 'NotebookEdit',
  // Web
  'WebSearch', 'WebFetch',
];

// Subagent-related tools — shown in their own dedicated config section.
// Risk levels drive the default "Select safe defaults" behavior.
export interface TaskTool {
  id: string;
  label: string;
  description: string;
  risk: 'safe' | 'medium' | 'high';
}

export const TASK_TOOLS: TaskTool[] = [
  { id: 'Task', label: 'Task', description: 'Spawn new subagents (largest blast radius)', risk: 'high' },
  { id: 'TaskStop', label: 'TaskStop', description: 'Stop a running subagent', risk: 'medium' },
  { id: 'TaskOutput', label: 'TaskOutput', description: 'Read subagent progress output', risk: 'safe' },
  { id: 'Monitor', label: 'Monitor', description: 'Watch a background process for events', risk: 'safe' },
];

