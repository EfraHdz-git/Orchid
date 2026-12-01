import { useEffect, useState } from "react";
import { useLoad } from "../App";
import { ago, post, type Bundle, type Bundles } from "../api";
import { Markdown } from "../md";
import { signWithPasskey } from "../passkey";
import { Drawer, Empty, ErrorNote, Fields, LinkButton, Pill } from "../ui";

// Company knowledge: rules and skills the company gives everyone's agents.
// /console/knowledge lists and manages them; /console/knowledge/<name> reads one.

const roles = ["junior", "senior", "staff", "admin"];
const statusTone = (s: string) => ({ active: "allow", pending: "accent", rejected: "deny", removed: "muted" })[s] ?? "";
const kindLabel: Record<string, string> = { rules: "Rules", skill: "Skill" };
const whereText = "Claude Code: CLAUDE.md and skills; Codex: AGENTS.md and skills; Antigravity: GEMINI.md";

function fromPath(): string {
  return decodeURIComponent(location.pathname.replace(/^\/console\/knowledge\/?/, "").split("/")[0] ?? "");
}

function Editor({ b, admin, done }: { b?: Bundle; admin: boolean; done: () => void }) {
  const [f, setF] = useState({ name: "", title: "", description: "", kind: "rules", content: "", reason: "", min_role: "junior", classification: "internal", agents: [] as string[], note: "" });
  const [err, setErr] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState("");
  const [saved, setSaved] = useState("");
  useEffect(() => {
    if (b) setF({ name: b.name, title: b.title, description: b.description, kind: b.kind, content: b.content, reason: "", min_role: b.min_role,
      classification: b.classification, agents: b.agents ?? [], note: "" });
  }, [b]);
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  // publish signs the exact revision with the admin's passkey; devices
  // verify that signature before writing anything into agents' files.
  const publish = async () => {
    setBusy(true);
    try {
      const begin = await post<{ unchanged?: boolean; ceremony?: string; options?: Parameters<typeof signWithPasskey>[0] }>(`/api/console/bundles/${b!.name}/publish/begin`, f);
      if (begin.unchanged) {
        setSaved("Already published: nothing changed."); setErr(undefined);
        return;
      }
      const assertion = await signWithPasskey(begin.options!);
      await post(`/api/console/bundles/${b!.name}/publish/finish?ceremony=${encodeURIComponent(begin.ceremony!)}`, assertion);
      setSaved("Signed and published."); setErr(undefined); done();
    } catch (e) { setErr(e instanceof DOMException ? new Error("the passkey signature was cancelled") : e); }
    finally { setBusy(false); }
  };
  const save = async (path: string, body: object) => {
    setBusy(true);
    try { await post(path, body); setErr(undefined); done(); } catch (e) { setErr(e); } finally { setBusy(false); }
  };
  const publishing = !!b && admin;
  return (
    <div className="form">
      {!b && <p className="sub" style={{ margin: 0 }}>{admin ? "Write it, then publish it from its page." : "Suggest rules or a skill for everyone's agents. Admins review it; you are told the outcome."}</p>}
      {!b && <label>Name (short, lowercase)<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value.toLowerCase() })} placeholder="deploy-ec2" /></label>}
      <label>Title<input value={f.title} onChange={set("title")} placeholder="Deploying to EC2" /></label>
      <label>Kind<select value={f.kind} onChange={set("kind")} disabled={!!b}><option value="rules">Rules: conventions every session follows</option><option value="skill">Skill: instructions the agent uses when relevant</option></select></label>
      {f.kind === "skill" && <label>When to use it (one line)<input value={f.description} onChange={set("description")} placeholder="deploying the API or a frontend to EC2" /></label>}
      <label>Content (Markdown)<textarea style={{ minHeight: 220 }} value={f.content} onChange={set("content")} placeholder={"## Steps\n1. ...\n\n- Never ...\n- Always ..."} /></label>
      {!b && !admin && <label>Why the team needs it<input value={f.reason} onChange={set("reason")} /></label>}
      {publishing && (
        <>
          <label>Who receives it<select value={f.min_role} onChange={set("min_role")}>{roles.map((r) => <option key={r} value={r}>{r === "junior" ? "everyone" : r === "admin" ? "admins only" : `${r} and above`}</option>)}</select></label>
          <label>Classification<select value={f.classification} onChange={set("classification")}><option>public</option><option>internal</option><option>confidential</option></select></label>
          <div><span className="count">Agents that receive it (none ticked: all). Limit confidential context to agents whose model provider you trust with it.</span>
            <div className="toolbar" style={{ marginTop: 6 }}>{["claude-code", "codex", "cursor", "antigravity"].map((a) => (
              <label key={a} className="count"><input type="checkbox" checked={f.agents.includes(a)}
                onChange={(e) => setF({ ...f, agents: e.target.checked ? [...f.agents, a] : f.agents.filter((x) => x !== a) })} /> {a}</label>))}</div>
          </div>
          <label>Note for the team (optional)<input value={f.note} onChange={set("note")} /></label>
        </>
      )}
      <div className="toolbar" style={{ margin: 0 }}>
        {!b && <button className="primary" disabled={busy || !f.name || !f.content.trim()} onClick={() => save("/api/console/bundles", f)}>{admin ? "Save draft" : "Submit for approval"}</button>}
        {publishing && <button className="primary" disabled={busy || !f.content.trim()} onClick={publish}>{b!.status === "active" ? "Sign and publish" : "Approve, sign and publish"}</button>}
        {publishing && b!.status === "pending" && (confirm === "reject"
          ? <><button className="danger" autoFocus disabled={busy} onClick={() => save(`/api/console/bundles/${b!.name}/reject`, { note: f.note })}>Yes, reject</button><button onClick={() => setConfirm("")}>Keep</button></>
          : <button className="danger" disabled={busy} onClick={() => setConfirm("reject")}>Reject</button>)}
        {publishing && b!.status === "active" && (confirm === "remove"
          ? <><button className="danger" autoFocus disabled={busy} onClick={() => save(`/api/console/bundles/${b!.name}/remove`, { note: f.note })}>Yes, remove it from every agent</button><button onClick={() => setConfirm("")}>Keep</button></>
          : <button className="danger" disabled={busy} onClick={() => setConfirm("remove")}>Remove</button>)}
        {saved && <span className="ok">{saved}</span>}
      </div>
      {publishing && <p className="count" style={{ margin: 0 }}>Publishing asks for your passkey: devices only write knowledge an admin signed, so a compromised hub cannot change what agents are told.</p>}
      {busy && publishing && <p className="count" style={{ margin: 0 }}>Waiting for your passkey...</p>}
      {f.content.trim() && <><h2>Preview</h2><div className="card"><Markdown source={f.content} /></div></>}
      <ErrorNote error={err} />
    </div>
  );
}

function Reader({ b, all, go }: { b: Bundle; all: Bundle[]; go: (n: string) => void }) {
  const live = b.status === "active" && b.mine;
  return (
    <div className="docs">
      <nav className="docs-nav" aria-label="Knowledge">
        <div className="docs-nav-title">Company knowledge</div>
        {all.map((x) => <button key={x.name} className={`nav ${x.name === b.name ? "on" : ""}`} aria-current={x.name === b.name ? "page" : undefined} onClick={() => go(x.name)}>{x.title}</button>)}
      </nav>
      <article className="docs-main">
        <div className="crumbs">Docs / Company knowledge / {b.title}</div>
        <h1>{b.title}</h1>
        <div className="toolbar"><Pill tone={statusTone(b.status)}>{b.status}</Pill><Pill tone="allow">{kindLabel[b.kind]}</Pill><Pill tone="muted">{b.classification}</Pill>
          <span className="count">revision {b.revision}, {ago(b.updated)}{b.decided_by ? ` by ${b.decided_by}` : ""}</span></div>
        {b.kind === "skill" && b.description && <p className="lead">Your agent uses it when {b.description}.</p>}
        {live
          ? <p className="sub">{b.kind === "rules" ? "Every session of your agents follows these." : "Your agents load this skill when it is relevant."} Written into your agents' own files by Owlid ({whereText}).</p>
          : <p className="sub">{b.status === "active" ? "Your agents do not receive this: it is for other roles." : `Not delivered to any agent (${b.status}).`}</p>}
        <Markdown source={b.content} />
      </article>
    </div>
  );
}

export function KnowledgePage() {
  const { data, error, reload } = useLoad<Bundles>("/api/console/bundles");
  const [name, setName] = useState(fromPath);
  const [sel, setSel] = useState(() => new URLSearchParams(location.search).get("bundle") ?? "");
  const [adding, setAdding] = useState(false);
  useEffect(() => {
    const onPop = () => setName(fromPath());
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  const go = (n: string) => { history.pushState(null, "", "/console/knowledge/" + encodeURIComponent(n)); setName(n); window.scrollTo(0, 0); };
  if (!data) return <><h1>Knowledge</h1>{error ? <ErrorNote error={error} /> : <Empty>Loading...</Empty>}</>;
  const admin = data.can_manage;
  const mine = data.bundles.filter((b) => b.status === "active" && b.mine);
  if (name) {
    const b = data.bundles.find((x) => x.name === name);
    const readable = b && (admin || b.mine || b.content);
    return readable ? <Reader b={b} all={mine.length ? mine : [b]} go={go} /> : <><h1>Knowledge</h1><Empty>{`No knowledge "${name}" for your role.`}</Empty></>;
  }
  const cur = data.bundles.find((b) => b.name === sel);
  const close = () => {
    setSel(""); setAdding(false);
    if (location.search) history.replaceState(null, "", location.pathname);
  };
  return (
    <>
      <h1>Knowledge</h1>
      <p className="sub">Rules and skills the company gives your agents. Owlid writes them into each agent's own files; admins decide who gets what, and anyone can suggest something.</p>
      <div className="toolbar">
        <button className="primary" onClick={() => { close(); setAdding(true); }}>{admin ? "Write knowledge" : "Suggest knowledge"}</button>
        <span className="count">{data.bundles.length} items</span>
      </div>
      {data.bundles.length === 0 ? <Empty>No company knowledge yet.</Empty> : (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Title</th><th>Kind</th><th>Status</th><th>Your agents</th><th className="num">Updated</th></tr></thead>
            <tbody>{data.bundles.map((b) => (
              <tr key={b.name}>
                <td><button className="link" onClick={() => (b.status === "active" && !admin && b.mine ? go(b.name) : (close(), setSel(b.name)))}>{b.title}</button><div className="count">{b.name}</div></td>
                <td>{kindLabel[b.kind]}</td>
                <td><Pill tone={statusTone(b.status)}>{b.status}</Pill></td>
                <td>{b.mine ? <Pill tone="allow">have it</Pill> : <span className="count">-</span>}</td>
                <td className="num">{ago(b.updated)}</td>
              </tr>
            ))}</tbody>
          </table>
        </div>
      )}
      <Drawer title={adding ? (admin ? "Write knowledge" : "Suggest knowledge") : cur?.title ?? ""} open={adding || !!cur} onClose={close}>
        {adding && <Editor admin={admin} done={() => { close(); reload(); }} />}
        {cur && (
          <>
            <Fields rows={[["Status", <Pill tone={statusTone(cur.status)}>{cur.status}</Pill>], ["Kind", kindLabel[cur.kind]],
              ["Suggested by", cur.submitted_by + (cur.reason ? `: ${cur.reason}` : "")], ["Decided by", cur.decided_by ? cur.decided_by + (cur.note ? `: ${cur.note}` : "") : ""]]} />
            {cur.status === "active" && !cur.mine && !admin && <p className="sub" style={{ marginTop: 14 }}>This is for other roles; its content is not shown to you.</p>}
            {cur.status === "active" && (cur.mine || admin) && <p style={{ marginTop: 14 }}><LinkButton href={`/console/knowledge/${encodeURIComponent(cur.name)}`}>Read it</LinkButton></p>}
            {admin && cur.status !== "removed" && <><h2>Edit and publish</h2><Editor b={cur} admin done={() => { reload(); }} /></>}
          </>
        )}
      </Drawer>
    </>
  );
}
