import { useEffect, useState } from "react";
import { useLoad } from "../App";
import { ago, post, type Catalog, type CatalogExample, type CatalogServer } from "../api";
import { Drawer, Empty, ErrorNote, Fields, LinkButton, Pill } from "../ui";

const roles = ["junior", "senior", "staff", "admin"];
const statusTone = (s: string) => ({ active: "allow", pending: "accent", rejected: "deny", removed: "muted" })[s] ?? "";
const authLabel: Record<string, string> = { none: "None", shared: "Company secret", personal: "Each person's own token" };
const blank = { name: "", title: "", description: "", url: "", command: "", args: "", auth: "none", reason: "" };

function AddForm({ admin, onDone }: { admin: boolean; onDone: () => void }) {
  const [f, setF] = useState(blank);
  const [err, setErr] = useState<unknown>();
  const set = (k: keyof typeof blank) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const submit = async () => {
    try {
      await post("/api/console/catalog", { ...f, args: f.args.trim() ? f.args.trim().split(/\s+/) : [] });
      setF(blank); onDone();
    } catch (e) { setErr(e); }
  };
  return (
    <div className="form">
      <p className="sub" style={{ margin: 0 }}>{admin
        ? "Add the server, then discover its tools and choose who gets them. Nothing reaches agents until you approve it."
        : "Suggest an MCP server for the team. Admins review its tools and decide who gets them; you are told the outcome."}</p>
      <label>Name (short, lowercase)<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value.toLowerCase() })} placeholder="github" /></label>
      <label>Title<input value={f.title} onChange={set("title")} placeholder="GitHub" /></label>
      <label>What it is for<input value={f.description} onChange={set("description")} placeholder="Issues and pull requests" /></label>
      <label>URL (https), for a remote server<input value={f.url} onChange={set("url")} placeholder="https://api.githubcopilot.com/mcp/" /></label>
      <label>Or a command, for a local server<input value={f.command} onChange={set("command")} placeholder="npx" /></label>
      {f.command && <label>Command arguments<input value={f.args} onChange={set("args")} placeholder="-y @company/mcp-server" /></label>}
      <label>Credentials<select value={f.auth} onChange={set("auth")}>{Object.entries(authLabel).map(([k, v]) => <option key={k} value={k}>{v}</option>)}</select></label>
      {!admin && <label>Why the team needs it<input value={f.reason} onChange={set("reason")} placeholder="Agents keep asking us to paste issue text" /></label>}
      <button className="primary" disabled={!f.name || (!f.url && !f.command)} onClick={submit}>{admin ? "Add server" : "Submit for approval"}</button>
      <ErrorNote error={err} />
    </div>
  );
}

function MyToken({ s, reload }: { s: CatalogServer; reload: () => void }) {
  const [tok, setTok] = useState("");
  const [err, setErr] = useState<unknown>();
  const save = async (clear: boolean) => {
    try { await post(`/api/console/catalog/${s.name}/credential`, clear ? { clear: true } : { secret: tok }); setTok(""); setErr(undefined); reload(); }
    catch (e) { setErr(e); }
  };
  return (
    <>
      <h2>Your token</h2>
      <p className="sub">{s.has_credential ? "Saved on the hub (encrypted). Your agents use it; it is never written to your machine's files." : "This server uses each person's own token. Your agents cannot use it until you add yours."}</p>
      <div className="form">
        <input type="password" autoComplete="off" value={tok} onChange={(e) => setTok(e.target.value)} placeholder={s.has_credential ? "Replace token" : "Paste your token"} aria-label="Token" />
        <div className="toolbar" style={{ margin: 0 }}>
          <button className="primary" disabled={!tok} onClick={() => save(false)}>Save token</button>
          {s.has_credential && <button className="danger" onClick={() => save(true)}>Remove</button>}
        </div>
      </div>
      <ErrorNote error={err} />
    </>
  );
}

function AdminPanel({ s, reload, close }: { s: CatalogServer; reload: () => void; close: () => void }) {
  const [secret, setSecret] = useState("");
  const [picked, setPicked] = useState<string[]>([]);
  const [access, setAccess] = useState<Record<string, string>>({});
  const [note, setNote] = useState("");
  const [examples, setExamples] = useState<CatalogExample[]>([]);
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState<unknown>();
  // The admin's typing survives reloads (listing tools, saving a secret):
  // patterns and examples are seeded once per server, ticks per discovery.
  useEffect(() => {
    setAccess(Object.fromEntries(roles.map((r) => [r, (s.access?.[r] ?? []).join(", ")])));
    setExamples(s.examples?.length ? s.examples : [{ prompt: "", result: "" }]);
    setConfirm("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.name]);
  const discoveredKey = (s.discovered ?? []).map((t) => t.hash).join(",");
  useEffect(() => {
    setPicked((s.tools.length ? s.tools : (s.discovered ?? []).filter((t) => !t.suspicious)).map((t) => t.name));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.name, discoveredKey]);
  const [confirm, setConfirm] = useState("");
  const act = async (path: string, body: object, working: string, after?: () => void) => {
    setBusy(working); setErr(undefined);
    try { await post(`/api/console/catalog/${s.name}/${path}`, body); reload(); after?.(); }
    catch (e) { setErr(e); }
    finally { setBusy(""); }
  };
  const accessMap = Object.fromEntries(Object.entries(access).map(([r, v]) => [r, v.split(",").map((g) => g.trim()).filter(Boolean)]).filter(([, g]) => g.length));
  const found = s.discovered ?? [];
  return (
    <>
      {s.auth === "shared" && (
        <>
          <h2>Company secret</h2>
          <p className="sub">{s.has_secret ? "Set (encrypted on the hub). Replace it below." : "Needed before the hub can list the tools."}</p>
          <div className="toolbar"><input type="password" autoComplete="off" value={secret} onChange={(e) => setSecret(e.target.value)} placeholder="Token" aria-label="Company secret" />
            <button disabled={!secret || !!busy} onClick={() => act("secret", { secret }, "Saving...", () => setSecret(""))}>Save secret</button></div>
        </>
      )}
      <h2>Tools</h2>
      {s.url ? (
        <>
          <p className="sub">The hub connects to the server and lists what it offers. Tick the tools to approve; flagged ones try to give the agent instructions.</p>
          <button disabled={!!busy} onClick={() => act("discover", {}, "Listing the server's tools...")}>{found.length ? "List the tools again" : "List the server's tools"}</button>
          {found.length > 0 && (
            <div className="tablewrap" style={{ marginTop: 10 }}>
              <table><tbody>
                {found.map((t) => (
                  <tr key={t.name}>
                    <td style={{ width: 28 }}><input type="checkbox" aria-label={t.name} checked={picked.includes(t.name)}
                      onChange={(e) => setPicked(e.target.checked ? [...picked, t.name] : picked.filter((n) => n !== t.name))} /></td>
                    <td><span className="mono">{t.name}</span><div className="count">{t.description}</div>{t.suspicious && <div className="err">Held: {t.suspicious}</div>}</td>
                  </tr>
                ))}
              </tbody></table>
            </div>
          )}
        </>
      ) : <p className="sub">A command server runs on each machine; the hub cannot list it. Devices pin its tools on first use.</p>}
      <h2>Who gets which tools</h2>
      <p className="sub">Tool name patterns per role, comma separated ("get_*, list_*" or "*"). A role also gets what lower roles get.</p>
      <div className="form">
        {roles.map((r) => <label key={r}>{r}<input value={access[r] ?? ""} onChange={(e) => setAccess({ ...access, [r]: e.target.value })} placeholder={r === "junior" ? "get_*, list_*" : ""} /></label>)}
        <div>
          <strong>Examples for the docs page</strong>
          <p className="count" style={{ margin: "2px 0 8px" }}>What people can ask their agent, and what they get back. Shown on the server's docs page; alerts link there.</p>
          {examples.map((ex, i) => (
            <div key={i} className="card form" style={{ marginBottom: 8 }}>
              <label>Prompt {i + 1}<textarea value={ex.prompt} onChange={(e) => setExamples(examples.map((x, k) => k === i ? { ...x, prompt: e.target.value } : x))}
                placeholder={`Use ${s.title} to ...`} /></label>
              <label>What you get (optional)<textarea value={ex.result ?? ""} onChange={(e) => setExamples(examples.map((x, k) => k === i ? { ...x, result: e.target.value } : x))}
                placeholder="Paste or describe a typical answer" /></label>
              {examples.length > 1 && <button className="ghost small" onClick={() => setExamples(examples.filter((_, k) => k !== i))}>Remove example</button>}
            </div>
          ))}
          {examples.length < 5 && <button className="small" onClick={() => setExamples([...examples, { prompt: "", result: "" }])}>Add an example</button>}
        </div>
        <label>Note for the team (optional)<input value={note} onChange={(e) => setNote(e.target.value)} /></label>
      </div>
      <div className="toolbar" style={{ marginTop: 12 }}>
        <button className="primary" disabled={!!busy || !Object.keys(accessMap).length || (!!s.url && !picked.length)}
          onClick={() => act("approve", { tools: picked, access: accessMap, note, examples: examples.filter((x) => x.prompt.trim()) }, "Publishing...")}>{s.status === "active" ? "Save and publish" : "Approve and publish"}</button>
        {s.status === "pending" && (confirm === "reject"
          ? <><button className="danger" autoFocus disabled={!!busy} onClick={() => act("reject", { note }, "Rejecting...", close)}>Yes, reject</button><button onClick={() => setConfirm("")}>Keep</button></>
          : <button className="danger" disabled={!!busy} onClick={() => setConfirm("reject")}>Reject</button>)}
        {s.status === "active" && (confirm === "remove"
          ? <><button className="danger" autoFocus disabled={!!busy} onClick={() => act("remove", { note }, "Removing...", close)}>Yes, remove it for everyone</button><button onClick={() => setConfirm("")}>Keep</button></>
          : <button className="danger" disabled={!!busy} onClick={() => setConfirm("remove")}>Remove from catalog</button>)}
      </div>
      {!busy && s.url && !found.length && <p className="count">List the server's tools first: you approve the exact tools it offers.</p>}
      {!busy && s.url && found.length > 0 && !picked.length && <p className="count">Tick at least one tool to approve.</p>}
      {!busy && !Object.keys(accessMap).length && <p className="count">Give at least one role a tool pattern.</p>}
      {busy && <p className="count">{busy}</p>}
      <ErrorNote error={err} />
    </>
  );
}

export function ToolsPage() {
  const { data, error, reload } = useLoad<Catalog>("/api/console/catalog");
  const [selName, setSel] = useState(() => new URLSearchParams(location.search).get("server") ?? "");
  const [adding, setAdding] = useState(false);
  const sel = data?.servers.find((s) => s.name === selName) ?? null;
  const close = () => {
    setSel(""); setAdding(false);
    if (location.search) history.replaceState(null, "", location.pathname); // closing forgets ?server=
  };
  const admin = !!data?.can_manage;
  return (
    <>
      <h1>Tools</h1>
      <p className="sub">Company MCP servers your agents use through Owlid. Admins decide who gets which tools; anyone can suggest one. Every call is still checked by policy.</p>
      <div className="toolbar">
        <button className="primary" onClick={() => { close(); setAdding(true); }}>{admin ? "Add a server" : "Suggest a server"}</button>
        <span className="count">{data?.servers.length ?? 0} servers</span>
      </div>
      <ErrorNote error={error} />
      {!data ? (error ? null : <Empty>Loading...</Empty>) : data.servers.length === 0 ? <Empty>No company servers yet.</Empty> : (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Server</th><th>Status</th><th>Your tools</th><th>Credentials</th><th className="num">Updated</th></tr></thead>
            <tbody>
              {data.servers.map((s) => (
                <tr key={s.name}>
                  <td><button className="link" onClick={() => { close(); setSel(s.name); }}>{s.title}</button><div className="count">{s.name}</div></td>
                  <td><Pill tone={statusTone(s.status)}>{s.status}</Pill></td>
                  <td>{s.status !== "active" ? "-" : !s.my_tools.length ? <span className="count">none for your role</span>
                    : s.tools.length ? `${s.tools.filter((t) => s.my_tools.some((g) => g === "*" || g === t.name || (g.endsWith("*") && t.name.startsWith(g.slice(0, -1))))).length} tools` : <span className="mono">{s.my_tools.join(", ")}</span>}</td>
                  <td>{s.auth === "personal" ? (s.has_credential ? <Pill tone="allow">your token set</Pill> : <Pill tone="ask">add your token</Pill>) : authLabel[s.auth]}</td>
                  <td className="num">{ago(s.updated)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <Drawer title={adding ? (admin ? "Add a server" : "Suggest a server") : sel?.title ?? ""} open={adding || !!sel} onClose={close}>
        {adding && <AddForm admin={admin} onDone={() => { setAdding(false); reload(); }} />}
        {sel && (
          <>
            <Fields rows={[
              ["Name", <span className="mono">{sel.name}</span>],
              ["Status", <Pill tone={statusTone(sel.status)}>{sel.status}</Pill>],
              ["What it is for", sel.description],
              ["Reached at", <span className="mono">{sel.url || [sel.command, ...(sel.args ?? [])].join(" ")}</span>],
              ["Credentials", authLabel[sel.auth]],
              ["Submitted by", sel.submitted_by + (sel.reason ? `: ${sel.reason}` : "")],
              ["Decided by", sel.decided_by ? sel.decided_by + (sel.note ? `: ${sel.note}` : "") : ""],
              ["Approved tools", sel.tools.length ? <span className="mono">{sel.tools.map((t) => t.name).join(", ")}</span> : ""],
              ["Your tools", sel.status === "active" ? (sel.my_tools.join(", ") || "none for your role") : ""],
            ]} />
            {sel.status === "active" && sel.my_tools.length > 0 && (
              <p style={{ marginTop: 16 }}><LinkButton href={`/console/docs/${encodeURIComponent(sel.name)}`} primary>Open the docs: how to use it</LinkButton></p>
            )}
            {sel.auth === "personal" && ((sel.status === "active" && sel.my_tools.length > 0) || (admin && sel.status !== "removed")) && <MyToken s={sel} reload={reload} />}
            {admin && sel.status !== "removed" && <AdminPanel s={sel} reload={reload} close={close} />}
          </>
        )}
      </Drawer>
    </>
  );
}
