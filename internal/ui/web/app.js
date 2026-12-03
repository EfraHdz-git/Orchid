// Owlid local UI. Every value that may come from an agent (commands, paths,
// reasons) is inserted with textContent, never as HTML.

const tokenKey = "owlid-token";
const m = location.hash.match(/token=([0-9a-f]+)/);
if (m) { sessionStorage.setItem(tokenKey, m[1]); history.replaceState(null, "", location.pathname); }
const token = sessionStorage.getItem(tokenKey) || "";

async function api(path, opts = {}) {
  const res = await fetch(path, { ...opts, headers: { "Authorization": "Bearer " + token, "Content-Type": "application/json" } });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw Object.assign(new Error(body.error || res.statusText), { status: res.status });
  return body;
}

// h builds elements; strings become text nodes.
function h(tag, attrs = {}, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (v !== false && v != null) el.setAttribute(k, v === true ? "" : v);
  }
  for (const kid of kids.flat(Infinity)) if (kid != null && kid !== false) el.append(kid instanceof Node ? kid : String(kid));
  return el;
}

const main = document.getElementById("main");
let view = sessionStorage.getItem("owlid-view") || "overview";
let timer = null;

const outcomeClass = { allow: "allow", deny: "deny", ask: "ask", park: "park" };
const pill = (o) => h("span", { class: "pill " + (outcomeClass[o] || "") }, o || "?");
const when = (t) => new Date(t).toLocaleString();
const ago = (t) => {
  const s = Math.max(0, (Date.now() - new Date(t)) / 1000);
  return s < 60 ? Math.round(s) + "s ago" : s < 3600 ? Math.round(s / 60) + "m ago" : Math.round(s / 3600) + "h ago";
};

function show(v) {
  closeDrawer();
  view = v;
  sessionStorage.setItem("owlid-view", v);
  document.querySelectorAll(".nav").forEach((b) => {
    b.classList.toggle("on", b.dataset.view === v);
    if (b.dataset.view === v) b.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
  render();
}

async function render(auto = false) {
  clearTimeout(timer);
  const typing = ["INPUT", "TEXTAREA", "SELECT"].includes(document.activeElement && document.activeElement.tagName);
  if (auto && typing) { timer = setTimeout(() => render(true), 4000); return; } // never rebuild under the cursor
  try {
    await views[view]();
    const label = document.querySelector(`.nav[data-view="${view}"]`)?.firstChild?.textContent?.trim() || view;
    main.prepend(h("div", { class: "crumbs" }, "This machine", h("span", { class: "sep" }, ">"), label));
  } catch (e) {
    main.replaceChildren(h("h1", {}, "Owlid"), h("p", { class: "err" }, e.message));
    if (e.status === 401) return; // a stale token never recovers: stop polling
  }
  timer = setTimeout(() => render(true), view === "policy" ? 60000 : 4000);
  refreshBadge();
}

async function refreshBadge() {
  try {
    const list = await api("/api/approvals");
    const b = document.getElementById("badge");
    b.textContent = list.length;
    b.hidden = list.length === 0;
  } catch { /* the main view shows errors */ }
}

const views = {
  async overview() {
    const [st, rows, ver] = await Promise.all([api("/api/status"), api("/api/audit?limit=1000"), api("/api/audit/verify")]);
    const d = st.daemon;
    const counts = { allow: 0, deny: 0, ask: 0, park: 0 };
    rows.forEach((r) => counts[r.decision.outcome] = (counts[r.decision.outcome] || 0) + 1);
    const autonomy = rows.length ? Math.round((counts.allow / rows.length) * 100) : 0;
    const why = d.setting === "auto" ? `auto: ${d.presence}, idle ${d.idle_seconds}s` : "manual override";
    const seg = h("div", { class: "seg" }, ["auto", "desk", "away"].map((mode) =>
      h("button", { class: d.setting === mode ? "on" : "", onclick: async () => { clearNotice(); await api("/api/mode", { method: "POST", body: JSON.stringify({ mode }) }).catch((e) => notify(e.message)); render(); } }, mode)));
    document.getElementById("foot").textContent = `owlid ${d.version} · ${st.user}`;
    main.replaceChildren(
      h("h1", {}, "Overview"),
      h("p", { class: "sub" }, "What your agents did, and what is waiting for you."),
      ...[attentionPanel(d.attention || [])].filter(Boolean),
      h("div", { class: "cards" },
        card("Mode", d.mode, why, seg),
        card("Open approvals", d.open, d.open ? "waiting or parked" : "nothing waiting"),
        card("Autonomy", autonomy + "%", `allowed without a human, last ${rows.length} calls`),
        card("Profile", st.profile || "none", "owlid profile use <name>"),
        card("Notifiers", (st.notifiers || []).join(" + ") || "none", "away-mode channels"),
        card("Audit log", ver.valid ? "valid" : "TAMPERED", `${ver.entries} entries, hash chain and signatures`)),
      h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, "Outcome"), h("th", { class: "num" }, "Calls"))),
        h("tbody", {}, Object.entries(counts).map(([o, n]) => h("tr", {}, h("td", {}, pill(o)), h("td", { class: "num" }, n))))));
  },

  async approvals() {
    const list = await api("/api/approvals");
    const items = list.map((r) => h("div", { class: "req" },
      h("div", {}, pill(r.parked ? "park" : "ask"), " ", h("strong", {}, r.tool_call.tool), " from ", r.tool_call.agent || "agent", " in ", r.tool_call.cwd || "?"),
      h("div", { class: "cmd" }, r.tool_call.normalized.command || (r.tool_call.normalized.paths || []).join(" ") || "(no target)"),
      h("div", { class: "meta" }, `${r.hit.message || "needs a decision"} · rule ${r.hit.rule_id || "default"} · tier ${r.hit.tier} · ${ago(r.created)} · ${r.id}`),
      r.hit.approvers ? h("div", { class: "meta" }, "requires approval from " + r.hit.approvers.join(" or ")) : null,
      r.hit.approvers
        ? h("div", { class: "actions" }, h("button", { class: "primary", onclick: (e) => walkup(r.id, e.currentTarget.closest(".req")) }, "Walk-up approval (QR)"))
        : h("div", { class: "actions" },
            h("button", { class: "primary", onclick: () => decide(r.id, "approve") }, "Approve"),
            h("button", { class: "danger", onclick: () => decide(r.id, "deny") }, "Deny"))));
    main.replaceChildren(h("h1", {}, "Approvals"),
      h("p", { class: "sub" }, "Approving a parked request lets the agent retry that exact action once."),
      items.length ? h("div", {}, items) : h("div", { class: "empty" }, "Nothing is waiting for you."));
  },

  async activity() {
    const rows = await api("/api/audit?limit=1000");
    const q = sessionStorage.getItem("owlid-q") || "";
    const of = sessionStorage.getItem("owlid-of") || "";
    const shown = rows.filter((r) => (!of || r.decision.outcome === of) &&
      (!q || [r.target, r.tool, r.decision.rule_id, r.session, r.cwd].join(" ").toLowerCase().includes(q.toLowerCase())));
    const search = h("input", { type: "search", placeholder: "Search commands, tools, rules, sessions", value: q, onchange: (e) => { sessionStorage.setItem("owlid-q", e.target.value); render(); } });
    const filter = h("select", { onchange: (e) => { sessionStorage.setItem("owlid-of", e.target.value); render(); } },
      ["", "allow", "ask", "park", "deny"].map((o) => h("option", { value: o, selected: o === of }, o || "all outcomes")));
    main.replaceChildren(h("h1", {}, "Activity"), h("p", { class: "sub" }, "Every decision, newest first. Select a command for details."),
      h("div", { class: "toolbar" }, search, filter, h("span", { class: "count" }, `${shown.length} of ${rows.length}`)),
      shown.length === 0 ? h("div", { class: "empty" }, rows.length ? "No decisions match this search." : "No decisions yet.") :
      scroll(h("table", {}, h("thead", {}, h("tr", {}, ["Time", "Outcome", "Tool", "Command or path", "Rule", "Seq"].map((t, i) => h("th", { class: (i === 5 ? "num " : "") + (i >= 4 ? "wide" : i === 2 ? "tool" : "") }, t)))),
        h("tbody", {}, shown.slice(0, 300).map((r) => h("tr", {},
          h("td", { class: "nowrap" }, ago(r.time)), h("td", {}, pill(r.decision.outcome)), h("td", { class: "tool" }, r.tool),
          h("td", { class: "target" }, h("button", { class: "link mono", onclick: () => details(r) }, short(r.target, 110))),
          h("td", { class: "wide" }, r.decision.rule_id || "default"), h("td", { class: "num wide" }, r.seq)))))));
  },

  async sessions() {
    const list = await api("/api/sessions");
    main.replaceChildren(h("h1", {}, "Sessions"), h("p", { class: "sub" }, "Agent sessions seen in the audit log."),
      list.length ? scroll(h("table", {}, h("thead", {}, h("tr", {}, ["Agent", "Project", "Last seen", "Allowed", "Asked", "Parked", "Denied", "Calls"].map((t, i) => h("th", { class: i >= 2 ? "num" : "" }, t)))),
        h("tbody", {}, list.map((s) => h("tr", {},
          h("td", {}, h("button", { class: "link", onclick: () => filterSession(s) }, s.agent || "agent"), h("div", { class: "mono faint" }, short(s.id, 14))),
          h("td", { class: "mono" }, short(s.cwd, 60)), h("td", { class: "num nowrap" }, ago(s.last)),
          ...["allow", "ask", "park", "deny"].map((o) => h("td", { class: "num" }, s.counts[o] || 0)),
          h("td", { class: "num" }, s.total)))))) : h("div", { class: "empty" }, "No sessions yet."));
  },

  async policy() {
    if (main.querySelector("#ptest")) return; // keep what the user typed
    const cmd = h("textarea", { id: "ptest", placeholder: "git push --force   or   Remove-Item -Recurse build" });
    const shell = h("select", {}, h("option", { value: "" }, "Bash / POSIX shell"), h("option", { value: "powershell" }, "PowerShell"));
    const cwd = h("input", { placeholder: "working directory (optional)", size: 48 });
    const out = h("div", {});
    const run = async () => {
      try {
        const res = await api("/api/policy/test", { method: "POST", body: JSON.stringify({ command: cmd.value, shell: shell.value, cwd: cwd.value }) });
        const v = res.verdict;
        out.replaceChildren(...[
          h("div", { class: "req" }, h("div", {}, verdictPill(v.decision), ` tier ${v.tier} · rule ${v.rule_id || "policy default"}`),
            v.message ? h("div", { class: "meta" }, v.message) : null, res.warning ? h("div", { class: "err" }, res.warning) : null),
          (v.commands || []).length > 1 ? scroll(h("table", {},
            h("thead", {}, h("tr", {}, h("th", {}, "Decision"), h("th", {}, "Command"), h("th", {}, "Rule"))),
            h("tbody", {}, v.commands.map((c) => h("tr", {},
              h("td", {}, verdictPill(c.decision)), h("td", { class: "mono" }, c.command), h("td", {}, c.rule_id || "default")))))) : null,
        ].filter(Boolean));
      } catch (e) { out.replaceChildren(h("p", { class: "err" }, e.message)); }
    };
    main.replaceChildren(h("h1", {}, "Policy tester"), h("p", { class: "sub" }, "How would Owlid decide this command, under your current profile and policies?"),
      cmd, h("div", { class: "toolbar" }, shell, cwd, h("button", { class: "primary", onclick: run }, "Test")), out);
  },
};

// attentionPanel lists signals worth a look; waiting requests are answered
// in Approvals, the others can be dismissed.
function attentionPanel(list) {
  if (!list.length) return null;
  const label = { waiting: "Waiting", conflict: "File conflict", loop: "Stuck agent" };
  return h("section", { class: "attention" },
    h("h2", {}, "Needs attention"),
    list.map((s) => h("div", { class: "signal " + s.kind },
      h("div", {}, h("strong", {}, label[s.kind] || s.kind), " ", h("span", { class: "meta" }, ago(s.since))),
      h("div", {}, s.summary),
      s.kind === "waiting"
        ? h("button", { class: "ghost", onclick: () => show("approvals") }, "Open approvals")
        : h("button", { class: "ghost", onclick: async () => {
            clearNotice();
            await api("/api/attention/dismiss", { method: "POST", body: JSON.stringify({ id: s.id }) }).catch((e) => notify(e.message));
            render();
          } }, "Dismiss"))));
}

function card(label, value, hint, extra) {
  return h("div", { class: "card" }, h("div", { class: "label" }, label), h("div", { class: "value" }, value), h("div", { class: "hint" }, hint), extra || null);
}

function short(s, n) { s = s || ""; return s.length > n ? s.slice(0, n - 3) + "..." : s; }

// The policy speaks of escalate; agents call the same thing ask.
const verdictPill = (d) => h("span", { class: "pill " + (d === "escalate" ? "ask" : outcomeClass[d] || "") }, d || "?");

// scroll lets a wide table scroll inside its own box on narrow screens.
const scroll = (table) => h("div", { class: "scroll" }, table);

// notify shows an error inline (role=alert) instead of a blocking dialog.
let noticeTimer = null;
function clearNotice() {
  clearTimeout(noticeTimer);
  document.getElementById("notice").hidden = true;
}

function notify(msg, ok = false) {
  const n = document.getElementById("notice");
  n.classList.toggle("good", ok);
  n.textContent = String(msg).replace(/`/g, "");
  n.hidden = false;
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => { n.hidden = true; }, 7000);
}

async function decide(id, action) {
  clearNotice();
  try { await api(`/api/approvals/${encodeURIComponent(id)}/${action}`, { method: "POST" }); }
  catch (e) { notify(e.message); }
  render();
}

// walkup shows a QR of the hub's approval page: the supervisor scans it
// with their phone and decides with their own passkey.
async function walkup(id, card) {
  clearNotice();
  try {
    const q = await api(`/api/approvals/${encodeURIComponent(id)}/walkup`);
    const ns = "http://www.w3.org/2000/svg";
    const n = q.rows.length;
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", `0 0 ${n} ${n}`);
    svg.setAttribute("class", "qr");
    svg.setAttribute("role", "img");
    svg.setAttribute("aria-label", "QR code for " + q.url);
    const bg = document.createElementNS(ns, "rect");
    bg.setAttribute("width", n); bg.setAttribute("height", n); bg.setAttribute("fill", "#fff");
    svg.append(bg);
    q.rows.forEach((row, y) => [...row].forEach((bit, x) => {
      if (bit !== "1") return;
      const m = document.createElementNS(ns, "rect");
      m.setAttribute("x", x); m.setAttribute("y", y); m.setAttribute("width", 1); m.setAttribute("height", 1); m.setAttribute("fill", "#000");
      svg.append(m);
    }));
    card.querySelector(".walkup")?.remove();
    card.append(h("div", { class: "walkup" }, svg,
      h("div", {}, h("strong", {}, "Walk-up approval"), h("p", { class: "meta" }, "The approver scans this with their phone and decides with their own passkey. You cannot approve your own request."),
        h("div", { class: "mono faint" }, q.url))));
    // Keep the QR steady (no full re-render), but watch the request: once
    // the approver decides on the hub, refresh and say so.
    clearTimeout(timer);
    const watch = async () => {
      if (!card.isConnected) return;
      try {
        const open = await api("/api/approvals");
        if (!open.some((r) => r.id === id)) { notify("Decided on the hub. The agent has been told.", true); render(); return; }
      } catch { /* keep watching */ }
      timer = setTimeout(watch, 2000);
    };
    timer = setTimeout(watch, 2000);
  } catch (e) { notify(e.message); }
}

function filterSession(s) {
  sessionStorage.setItem("owlid-q", s.id);
  sessionStorage.setItem("owlid-of", "");
  show("activity");
}

const drawer = document.getElementById("drawer");
function closeDrawer() {
  drawer.classList.remove("open");
  drawer.setAttribute("aria-hidden", "true");
}
document.getElementById("drawer-close").addEventListener("click", closeDrawer);
document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeDrawer(); });
main.addEventListener("click", (e) => { if (drawer.classList.contains("open") && !e.target.closest(".link")) closeDrawer(); });

function details(r) {
  document.getElementById("drawer-title").textContent = `Decision ${r.seq}`;
  const rows = [["Outcome", pill(r.decision.outcome)], ["Reason", r.decision.reason], ["Rule", r.decision.rule_id || "policy default"],
    ["Tier", r.decision.tier], ["Decided by", r.decision.decided_by], ["Approvers", (r.approvers || []).join(", ")],
    ["Agent", r.agent], ["Tool", r.tool + (r.shell ? ` (${r.shell})` : "")], ["Target", h("span", { class: "mono" }, r.target)],
    ["Project", h("span", { class: "mono" }, r.cwd)], ["Presence", r.presence], ["Machine", r.machine], ["Session", h("span", { class: "mono" }, r.session)],
    ["Time", when(r.time)], ["Latency", `${r.decision.latency_ms} ms`]];
  document.getElementById("drawer-body").replaceChildren(h("dl", {}, rows.filter(([, v]) => v !== "" && v != null).map(([k, v]) => [h("dt", {}, k), h("dd", {}, v)])));
  drawer.classList.add("open");
  drawer.setAttribute("aria-hidden", "false");
  document.getElementById("drawer-close").focus();
}

document.querySelectorAll(".nav").forEach((b) => b.addEventListener("click", () => show(b.dataset.view)));
// `owlid ui` opened in an existing tab only changes the hash: pick up the new token.
window.addEventListener("hashchange", () => { if (/token=/.test(location.hash)) location.reload(); });
if (!token) {
  main.replaceChildren(h("h1", {}, "Owlid"), h("p", { class: "err" }, "No session token. Open the UI from a terminal with: owlid ui"));
} else {
  show(view);
}
