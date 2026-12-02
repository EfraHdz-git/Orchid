import { useState } from "react";
import { useLoad } from "../App";
import { ago, post, type Overview, type Person } from "../api";
import { Drawer, Empty, ErrorNote, Fields, Icon, LinkButton, Pill } from "../ui";

const roles = ["junior", "senior", "staff", "admin"];
const blankForm = { name: "", display: "", role: "junior", phone: "" };
const roleTone = (r: string) => (r === "admin" || r === "staff" ? "allow" : r === "senior" ? "ask" : "park");

function Invite({ url }: { url: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="card" style={{ marginTop: 12 }}>
      <p style={{ marginTop: 0 }}>Send this link to the person. It works once, for 72 hours, and creates their passkey on the device they open it on (use Safari or Chrome, not an in-app browser).</p>
      <p className="mono">{url}</p>
      <button onClick={() => navigator.clipboard.writeText(url).then(() => setCopied(true))}><Icon name="copy" size={15} /> {copied ? "Copied" : "Copy link"}</button>
    </div>
  );
}

export function TeamPage() {
  const { data: people, error, reload } = useLoad<Person[]>("/api/console/people");
  const { data: o, reload: reloadO } = useLoad<Overview>("/api/console/overview");
  const isAdmin = o?.me.role === "admin";
  const [sel, setSel] = useState<Person | null>(null);
  const [adding, setAdding] = useState(false);
  const [form, setForm] = useState(blankForm);
  const [invite, setInvite] = useState("");
  const [confirmRemove, setConfirmRemove] = useState(false);
  const [err, setErr] = useState<unknown>();
  const close = () => { setSel(null); setAdding(false); setInvite(""); setErr(undefined); setForm(blankForm); setConfirmRemove(false); };
  const remove = async () => {
    if (!sel) return;
    try { await post(`/api/console/people/${sel.name}/remove`, {}); close(); refresh(); }
    catch (e) { setErr(e); }
  };
  const refresh = () => { reload(); reloadO(); };

  const add = async () => {
    try {
      const r = await post<{ invite: string }>("/api/console/people", form);
      setInvite(r.invite); setErr(undefined); refresh();
    } catch (e) { setErr(e); }
  };
  const setRole = async (role: string) => {
    if (!sel) return;
    try { await post(`/api/console/people/${sel.name}/role`, { role }); setSel({ ...sel, role }); setErr(undefined); refresh(); }
    catch (e) { setErr(e); }
  };
  const reinvite = async () => {
    if (!sel) return;
    try { const r = await post<{ invite: string }>(`/api/console/people/${sel.name}/invite`, {}); setInvite(r.invite); }
    catch (e) { setErr(e); }
  };

  return (
    <>
      <h1>Team</h1>
      <p className="sub">Who can approve what. Roles rank junior, senior, staff, admin; a route to @senior is approved by senior or above.</p>
      {o && (
        <div className="card banner" style={{ marginBottom: 16 }}>
          <span>
            {o.roster.version ? <>Team roster <strong>v{o.roster.version}</strong> signed by {o.roster.signer}. </> : <strong>No signed roster yet. </strong>}
            {o.roster.pending ? <span className="err">Changes are waiting for an admin's signature; devices keep trusting the last signed roster.</span> : <span className="ok">Up to date.</span>}
            {o.roster.pending && !isAdmin && <span className="count"> Ask an admin to sign it.</span>}
          </span>
          {o.roster.pending && isAdmin && <LinkButton href="/team" primary>Sign with my passkey</LinkButton>}
        </div>
      )}
      {o && (
        <div className="card banner" style={{ marginBottom: 16 }}>
          <span>
            <strong>{o.me.away ? "You are unavailable." : "You are available."}</strong>{" "}
            <span className="count">{o.me.away
              ? "Requests for your group go to the others in it, or straight to the backups."
              : "Requests for your group reach you first. Mark yourself unavailable when you are out."}</span>
          </span>
          <button role="switch" aria-checked={!o.me.away} aria-label="Available" className={`switch ${o.me.away ? "" : "on"}`}
            onClick={() => post("/api/console/me/availability", { away: !o.me.away }).then(reloadO, setErr)}><span /></button>
        </div>
      )}
      <div className="toolbar">
        {isAdmin && <button className="primary" onClick={() => { close(); setAdding(true); }}>Add person</button>}
        <span className="count">{people?.length ?? 0} people</span>
      </div>
      <ErrorNote error={error} />
      {!people ? <Empty>Loading...</Empty> : (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Name</th><th>Role</th><th>Groups</th><th>WhatsApp</th><th className="num">Passkeys</th></tr></thead>
            <tbody>
              {people.map((p) => (
                <tr key={p.name}>
                  <td><button className="link" onClick={() => { close(); setSel(p); }}>{p.display}</button><div className="count">{p.name}</div></td>
                  <td><Pill tone={roleTone(p.role)}>{p.role}</Pill></td>
                  <td>{(p.groups ?? []).join(", ") || "-"}</td>
                  <td className="mono">{p.phone || "-"}</td>
                  <td className="num">{p.passkeys}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <Drawer title={adding ? "Add person" : sel?.display ?? ""} open={adding || !!sel} onClose={close}>
        {adding && (
          invite ? <Invite url={invite} /> : (
            <div className="form">
              <label>Login name<input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value.toLowerCase() })} placeholder="jdoe" /></label>
              <label>Full name<input value={form.display} onChange={(e) => setForm({ ...form, display: e.target.value })} placeholder="Jane Doe" /></label>
              <label>Role<select value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value })}>{roles.map((r) => <option key={r}>{r}</option>)}</select></label>
              <label>WhatsApp (optional, with country code)<input value={form.phone} onChange={(e) => setForm({ ...form, phone: e.target.value })} placeholder="5215512345678" /></label>
              <button className="primary" onClick={add} disabled={!form.name}>Create and get invite link</button>
              <ErrorNote error={err} />
            </div>
          )
        )}
        {sel && (
          <>
            <Fields rows={[
              ["Login", <span className="mono">{sel.name}</span>],
              ["Role", <Pill tone={roleTone(sel.role)}>{sel.role}</Pill>],
              ["Groups", (sel.groups ?? []).join(", ")],
              ["WhatsApp", sel.phone],
              ["Passkeys", sel.passkeys],
              ["Added", ago(sel.created)],
            ]} />
            {isAdmin && (
              <>
                {sel.name !== o?.me.name ? (
                  <>
                    <h2>Change role</h2>
                    <div className="toolbar">
                      {roles.map((r) => <button key={r} aria-pressed={r === sel.role} className={r === sel.role ? "primary" : ""} disabled={r === sel.role} onClick={() => setRole(r)}>{r}</button>)}
                    </div>
                    <p className="sub">Role changes take effect on the hub at once, and on devices after an admin signs the new roster.</p>
                  </>
                ) : <p className="sub">Another admin changes your own role.</p>}
                <h2>New passkey</h2>
                <button onClick={reinvite}>Issue an invite link</button>
                {invite && <Invite url={invite} />}
                {sel.name !== o?.me.name && (
                  <>
                    <h2>Offboarding</h2>
                    <p className="sub">Removes {sel.display} from the team in one step: their devices, passkeys, assistant connections and tokens. Their agents lose the company's tools and knowledge at once. Past requests stay in the history.</p>
                    {confirmRemove
                      ? <div className="toolbar"><button className="danger" autoFocus onClick={remove}>Yes, remove {sel.display}</button><button onClick={() => setConfirmRemove(false)}>Keep</button></div>
                      : <button className="danger" onClick={() => setConfirmRemove(true)}>Remove from the team</button>}
                  </>
                )}
              </>
            )}
            <ErrorNote error={err} />
          </>
        )}
      </Drawer>
    </>
  );
}
