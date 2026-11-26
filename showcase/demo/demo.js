// Orchid showcase: a scripted replay of a supervised Claude Code session.
// Static content only (no network calls). Visitors can answer on the phone; otherwise a default is chosen.
(() => {
  const $ = (id) => document.getElementById(id);
  const logEl = $('log');
  const phoneEl = $('phone-body');
  const ORDER = ['claude', 'hooks', 'engine', 'cloud', 'phone'];

  let runId = 0;
  let paused = false;

  // ---------- timing (pause-aware, cancelled by Replay) ----------
  const tick = (ms) => new Promise((r) => setTimeout(r, ms));
  async function sleep(ms, id) {
    let left = ms;
    while (left > 0) {
      if (id !== runId) throw new Error('cancelled');
      if (!paused) left -= 50;
      await tick(50);
    }
    if (id !== runId) throw new Error('cancelled');
  }

  // ---------- rendering helpers ----------
  function line(cls, text) {
    const li = document.createElement('li');
    li.className = cls;
    li.textContent = text;
    logEl.appendChild(li);
    logEl.scrollTop = logEl.scrollHeight;
    return li;
  }
  function toolLine(name, arg) {
    const li = document.createElement('li');
    li.className = 'tool';
    const b = document.createElement('b');
    b.textContent = name;
    li.append('> ', b, ' ' + arg);
    logEl.appendChild(li);
    logEl.scrollTop = logEl.scrollHeight;
  }
  function card(title, body, cls = '') {
    const div = document.createElement('div');
    div.className = 'card ' + cls;
    const small = document.createElement('small');
    small.textContent = title;
    div.append(small, document.createTextNode(body));
    phoneEl.prepend(div);
    while (phoneEl.children.length > 6) phoneEl.lastChild.remove();
    return div;
  }
  const status = (text, cls = '') => { const s = $('phone-status'); s.textContent = text; s.className = 'status ' + cls; };
  const caption = (text) => { $('caption').textContent = text; };
  const hook = (text) => { $('hook-name').textContent = text; };

  function activate(node) {
    document.querySelectorAll('.node').forEach((n) => n.classList.toggle('active', n.dataset.node === node));
  }
  async function path(nodes, id) {
    for (let i = 0; i < nodes.length; i++) {
      activate(nodes[i]);
      if (i < nodes.length - 1) {
        const a = nodes[i], b = nodes[i + 1];
        const forward = ORDER.indexOf(a) < ORDER.indexOf(b);
        const key = forward ? `${a}-${b}` : `${b}-${a}`;
        const link = document.querySelector(`[data-link="${key}"]`);
        if (link) {
          link.classList.remove('pulse', 'back');
          void link.offsetWidth; // restart the CSS animation
          link.classList.add('pulse');
          if (!forward) link.classList.add('back');
        }
        await sleep(520, id);
      }
    }
  }

  // Phone decision card: resolves with the clicked option, or the default when the countdown ends.
  function ask(title, body, why, options, defIndex, seconds, id) {
    const c = card(title, body, 'urgent');
    if (why) { const w = document.createElement('div'); w.className = 'why'; w.textContent = why; c.appendChild(w); }
    const row = document.createElement('div');
    row.className = 'actions';
    const timer = document.createElement('div');
    timer.className = 'timer';
    c.append(row, timer);
    return new Promise((resolve, reject) => {
      let left = seconds * 1000;
      let done = false;
      const buttons = options.map((o, i) => {
        const b = document.createElement('button');
        b.type = 'button';
        b.textContent = o.label;
        if (o.style) b.className = o.style;
        b.addEventListener('click', () => finish(i, false));
        row.appendChild(b);
        return b;
      });
      function finish(i, auto) {
        if (done) return;
        done = true;
        buttons.forEach((b, j) => { b.disabled = true; if (j === i) b.classList.add('chosen'); });
        timer.textContent = auto ? 'No answer: demo picked "' + options[i].label + '"' : 'You chose "' + options[i].label + '"';
        resolve(i);
      }
      (async function countdown() {
        while (!done) {
          if (id !== runId) { done = true; reject(new Error('cancelled')); return; }
          if (!paused) left -= 100;
          timer.textContent = 'Tap an option, or the demo picks "' + options[defIndex].label + '" in ' + Math.ceil(left / 1000) + 's';
          if (left <= 0) { finish(defIndex, true); return; }
          await tick(100);
        }
      })();
    });
  }

  // ---------- the scripted session ----------
  async function run(id) {
    logEl.innerHTML = '';
    phoneEl.innerHTML = '';
    status('Idle');
    activate(null);
    hook('waiting');

    caption('A developer starts a supervised Claude Code session on a payments service.');
    line('say', '$ claude');
    await sleep(900, id);
    hook('SessionStart');
    await path(['claude', 'hooks', 'engine'], id);
    line('orchid', 'Orchid: session registered. Policy: reads, edits and tests run freely; git push and dangerous commands need approval.');
    status('Live', 'live');
    card('Session supervised', 'payments-service · rules loaded');
    caption('SessionStart registers the supervised session; its policy comes from the Orchid panel in VS Code.');
    await sleep(2600, id);

    line('say', 'Claude: I will add retries to the card charge flow and cover them with tests.');
    await sleep(1000, id);
    const work = [
      ['Read', 'src/payments/charge.ts', null, null],
      ['Edit', 'src/payments/charge.ts (+24 -6)', null, 'Edited charge.ts'],
      ['Bash', 'npm test', '42 passed, 0 failed', 'Tests passing (42)'],
    ];
    caption('Every tool call passes the PreToolUse gate. Work the policy allows runs instantly.');
    for (const [tool, arg, out, update] of work) {
      toolLine(tool, arg);
      hook('PreToolUse');
      await path(['claude', 'hooks', 'engine'], id);
      line('allow', '  allowed by policy');
      if (out) line('out', out);
      if (update) {
        hook('PostToolUse');
        await path(['engine', 'cloud', 'phone'], id);
        card('Progress', update);
      }
      await sleep(700, id);
    }
    caption('PostToolUse streams progress to the phone, so you can see the work without opening the laptop.');
    await sleep(2200, id);

    // Risky action
    toolLine('Bash', 'git push --force origin main');
    hook('PreToolUse');
    await path(['claude', 'hooks', 'engine'], id);
    line('held', '  HELD by Orchid: waiting for a decision');
    caption('PreToolUse holds the command: git push is not in this session’s allowed commands, so it needs a human.');
    await sleep(2200, id);
    await path(['engine', 'cloud', 'phone'], id);
    status('Needs you', 'alert');
    caption('Orchid Cloud relays it to your phone over SSE. The command will not run until you answer.');
    const pick = await ask('Approval needed', 'The agent wants to force-push to main.',
      'Policy: git push needs approval in this session.',
      [{ label: 'Approve', style: 'primary' }, { label: 'Reject', style: 'danger' }, { label: 'Snooze' }], 1, 9, id);
    status('Live', 'live');
    await path(['phone', 'cloud', 'engine', 'hooks', 'claude'], id);
    if (pick === 0) {
      line('allow', '  approved from phone');
      line('out', '+ 3f2a9c1...e81b77d main -> main (forced update)');
      caption('Approved: the hook returns allow and the original command runs.');
    } else {
      line('deny', pick === 1
        ? '  denied. Reason: "Force push to main rejected from phone."'
        : '  snoozed: blocked for now, Orchid will ask again in 10 minutes.');
      await sleep(1100, id);
      line('say', 'Claude: Understood. I will push a feature branch and open a pull request instead.');
      await sleep(900, id);
      toolLine('Bash', 'git push origin fix/charge-retries');
      hook('PreToolUse');
      await path(['claude', 'hooks', 'engine'], id);
      line('allow', '  allowed: approved alternative, a feature branch push');
      line('out', 'branch pushed, pull request #128 opened');
      caption('The deny reason goes back to Claude, which adapts. The safer alternative passes on its own.');
    }
    await sleep(2600, id);

    // Structured question
    line('say', 'Claude needs a decision: which retry strategy should failed card charges use?');
    toolLine('AskUserQuestion', '3 options');
    hook('PreToolUse · AskUserQuestion');
    await path(['claude', 'hooks', 'engine', 'cloud', 'phone'], id);
    status('Needs you', 'alert');
    caption('Questions arrive as structured options, never as free text typed into a live session.');
    const opts = ['Exponential backoff', 'Fixed 3 retries', 'No retries'];
    const answer = await ask('Question from the agent', 'Retry strategy for failed card charges?', null,
      opts.map((label, i) => ({ label, style: i === 0 ? 'primary' : '' })), 0, 9, id);
    status('Live', 'live');
    await path(['phone', 'cloud', 'engine', 'hooks', 'claude'], id);
    line('orchid', '  answer delivered through the hook: "' + opts[answer] + '"');
    await sleep(900, id);
    line('say', 'Claude: Using "' + opts[answer].toLowerCase() + '" and updating the tests.');
    toolLine('Edit', 'src/payments/charge.ts (+9 -2)');
    toolLine('Bash', 'npm test');
    await path(['claude', 'hooks', 'engine'], id);
    line('out', '44 passed, 0 failed');
    await sleep(1800, id);

    // Stop
    hook('Stop');
    await path(['claude', 'hooks', 'engine', 'cloud', 'phone'], id);
    card('Session finished', '3 files changed · 44 tests passing · PR #128 ready for review', 'done');
    status('Done');
    caption('Stop: the session summary lands on your phone. Replaying in a few seconds.');
    await sleep(9000, id);
    start();
  }

  function start() {
    runId += 1;
    paused = false;
    $('btn-pause').textContent = 'Pause';
    run(runId).catch((e) => { if (e.message !== 'cancelled') console.error(e); });
  }

  $('btn-replay').addEventListener('click', start);
  $('btn-pause').addEventListener('click', () => {
    paused = !paused;
    $('btn-pause').textContent = paused ? 'Resume' : 'Pause';
  });
  setTimeout(start, 500);
})();
