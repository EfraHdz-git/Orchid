import { useEffect, useState } from "react";
import { useLoad } from "../App";
import { ago, post, type Catalog, type CatalogServer } from "../api";
import { Drawer, Empty, ErrorNote, Fields, Icon, Pill } from "../ui";

const roles = ["junior", "senior", "staff", "admin"];
const statusTone = (s: string) => ({ active: "allow", pending: "accent", rejected: "deny", removed: "muted" })[s] ?? "";
const authLabel: Record<string, string> = { none: "None", shared: "Company secret", personal: "Each person's own token" };
// globMatch mirrors the hub's tool patterns ("get_*", "*").
function globMatch(g: string, name: string): boolean {
  if (g === "") return name === "";
  if (g[0] === "*") return [...Array(name.length + 1).keys()].some((i) => globMatch(g.slice(1), name.slice(i)));
  if (name === "") return false;
  return (g[0] === "?" || g[0] === name[0]) && globMatch(g.slice(1), name.slice(1));
}

// HowToUse shows a person what they got and an example prompt to try.
function HowToUse({ s }: { s: CatalogServer }) {
  const [copied, setCopied] = useState(false);
  const mine = s.tools.filter((t) => s.my_tools.some((g) => globMatch(g, t.name)));
  const example = s.example || `Use the ${s.title} tools to help with this task.`;
  return (
    <>
      <h2>How to use it</h2>
      <p className="sub">Your agents (Claude Code, Codex, Cursor, Antigravity) have these tools through Owlid; open sessions pick them up automatically. Try asking your agent:</p>
      <div className="card">
        <p className="mono" style={{ marginTop: 0 }}>{example}</p>
        <button onClick={() => navigator.clipboard.writeText(example).then(() => setCopied(true))}><Icon name="copy" size={15} /> {copied ? "Copied" : "Copy prompt"}</button>
      </div>
      {mine.length > 0 ? (
        <div className="tablewrap" style={{ marginTop: 12 }}>
          <table><tbody>
            {mine.map((t) => <tr key={t.name}><td><span className="mono">{s.name}__{t.name}</span><div className="count">{t.description}</div></td></tr>)}
          </tbody></table>
        </div>
      ) : <p className="sub" style={{ marginTop: 12 }}>Your role gets tools matching: <span className="mono">{s.my_tools.join(", ")}</span></p>}
      <p className="count">Every call is still checked by policy: some may ask for approval.</p>
    </>
  );
}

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
  const [example, setExample] = useState("");
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState<unknown>();
  useEffect(() => {
    setPicked((s.tools.length ? s.tools : (s.discovered ?? []).filter((t) => !t.suspicious)).map((t) => t.name));
    setAccess(Object.fromEntries(roles.map((r) => [r, (s.access?.[r] ?? []).join(", ")])));
    setExample(s.example ?? "");
  }, [s]);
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
        <label>Example prompt people can try (shown on this page and linked from the alerts)<input value={example} onChange={(e) => setExample(e.target.value)} placeholder={`Use the ${s.title} tools to ...`} /></label>
        <label>Note for the team (optional)<input value={note} onChange={(e) => setNote(e.target.value)} /></label>
      </div>
      <div className="toolbar" style={{ marginTop: 12 }}>
        <button className="primary" disabled={!!busy || !Object.keys(accessMap).length || (!!s.url && !picked.length)}
          onClick={() => act("approve", { tools: picked, access: accessMap, note, example }, "Publishing...")}>{s.status === "active" ? "Save and publish" : "Approve and publish"}</button>
        {s.status === "pending" && <button className="danger" disabled={!!busy} onClick={() => act("reject", { note }, "Rejecting...", close)}>Reject</button>}
        {s.status === "active" && <button className="danger" disabled={!!busy} onClick={() => act("remove", { note }, "Removing...", close)}>Remove from catalog</button>}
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
  const close = () => { setSel(""); setAdding(false); };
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
      {!data ? <Empty>Loading...</Empty> : data.servers.length === 0 ? <Empty>No company servers yet.</Empty> : (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Server</th><th>Status</th><th>Your tools</th><th>Credentials</th><th className="num">Updated</th></tr></thead>
            <tbody>
              {data.servers.map((s) => (
                <tr key={s.name}>
                  <td><button className="link" onClick={() => { close(); setSel(s.name); }}>{s.title}</button><div className="count">{s.name}</div></td>
                  <td><Pill tone={statusTone(s.status)}>{s.status}</Pill></td>
                  <td>{s.status !== "active" ? "-" : s.my_tools.length ? <span className="mono">{s.my_tools.join(", ")}</span> : <span className="count">none for your role</span>}</td>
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
            {sel.status === "active" && sel.my_tools.length > 0 && <HowToUse s={sel} />}
            {sel.auth === "personal" && sel.status === "active" && sel.my_tools.length > 0 && <MyToken s={sel} reload={reload} />}
            {admin && sel.status !== "removed" && <AdminPanel s={sel} reload={reload} close={close} />}
          </>
        )}
      </Drawer>
    </>
  );
}
