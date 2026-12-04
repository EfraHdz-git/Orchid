import { useState } from "react";
import { useLoad } from "../App";
import { ago, api, type DeviceRow } from "../api";
import { Drawer, Empty, ErrorNote, Fields, Pill } from "../ui";

const agentName: Record<string, string> = { "claude-code": "Claude Code", codex: "Codex", cursor: "Cursor", antigravity: "Antigravity" };

function health(d: DeviceRow): [string, string] {
  const seen = Date.now() - new Date(d.last_seen).getTime();
  if (!d.audit.seq) return ["park", "audit not reported"];
  if (seen > 24 * 3600 * 1000) return ["deny", "silent for 24 h"];
  if (d.posture?.agents.some((a) => a.installed && !a.hooked)) return ["deny", "agent not hooked"];
  return ["allow", "reporting"];
}

export function DevicesPage() {
  const { data, error, reload } = useLoad<DeviceRow[]>("/api/console/devices", 15000);
  const [sel, setSel] = useState<DeviceRow | null>(null);
  const [armed, setArmed] = useState(false);
  const [err, setErr] = useState<unknown>();
  const [reason, setReason] = useState("");
  const [stopArmed, setStopArmed] = useState(false);
  const contain = async (what: "stop" | "resume") => {
    if (!sel) return;
    try {
      await api(`/api/console/devices/${sel.id}/${what}`, { method: "POST", body: JSON.stringify({ reason }) });
      setReason(""); setStopArmed(false); setSel(null); reload();
    } catch (e) { setErr(e); }
  };
  const revoke = async () => {
    if (!sel) return;
    if (!armed) { setArmed(true); return; } // two-step, no dialog
    try {
      await api(`/api/console/devices/${sel.id}`, { method: "DELETE" });
      setSel(null); setArmed(false); reload();
    } catch (e) { setErr(e); }
  };
  const rows = data ?? [];
  return (
    <>
      <h1>Devices</h1>
      <p className="sub">Machines whose agents report to this hub. Audit escrow proves each one's log is complete and unedited up to its last report.</p>
      <ErrorNote error={error} />
      {!data ? <Empty>Loading...</Empty> : rows.length === 0 ? <Empty>No devices yet. Run owlid login on a machine.</Empty> : (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Device</th><th>Owner</th><th>Health</th><th>Last seen</th><th className="num">Audit verified to</th></tr></thead>
            <tbody>
              {rows.map((d) => {
                const [tone, label] = health(d);
                return (
                  <tr key={d.id}>
                    <td><button className="link" onClick={() => { setSel(d); setArmed(false); setErr(undefined); }}>{d.name}</button></td>
                    <td>{d.owner}</td>
                    <td><Pill tone={tone}>{label}</Pill></td>
                    <td className="nowrap">{ago(d.last_seen)}</td>
                    <td className="num">{d.audit.seq ? `entry ${d.audit.seq}` : "-"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <Drawer title={sel?.name ?? "Device"} open={!!sel} onClose={() => setSel(null)}>
        {sel && (
          <>
            <Fields rows={[
              ["Owner", sel.owner],
              ["Enrolled", new Date(sel.created).toLocaleString()],
              ["Last seen", ago(sel.last_seen)],
              ["Audit", sel.audit.seq ? `verified to entry ${sel.audit.seq}, reported ${ago(sel.audit.reported)}` : "not reported yet"],
              ["Chain head", sel.audit.hash ? <span className="mono">{sel.audit.hash}</span> : ""],
              ["Audit key", sel.audit.key ? <span className="mono">{sel.audit.key}</span> : ""],
              ["Device id", <span className="mono">{sel.id}</span>],
            ]} />
            <h2>Posture</h2>
            {!sel.posture ? <p className="sub">Not reported yet (devices report every 5 minutes).</p> : (
              <Fields rows={[
                ...sel.posture.agents.filter((a) => a.installed).map((a): [string, React.ReactNode] => [
                  agentName[a.name] ?? a.name,
                  <span><span className={`pill ${a.hooked ? "allow" : "deny"}`}>{a.hooked ? "supervised" : "not hooked"}</span> <span className="count">{a.detail}</span></span>]),
                ["Managed settings", sel.posture.managed ? "Owlid's hook is locked by Claude Code's managed settings" : "not locked (users can remove the hook)"],
                ["Gateway", sel.posture.gateway ? "registered with Claude Code" : "not registered"],
                ["Profile", sel.posture.profile || "none"],
                ["Owlid version", sel.posture.version],
                ["Reported", ago(sel.posture.at)],
              ]} />
            )}
            <h2>Kill switch</h2>
            {sel.stopped ? (
              <>
                <p className="err">Agents on this machine were stopped {ago(sel.stopped.at)} by {sel.stopped.by}: {sel.stopped.reason}. Every agent action is denied.</p>
                <button className="primary" onClick={() => contain("resume")}>Resume agents</button>
              </>
            ) : (
              <>
                <p className="sub">Denies every agent action on this machine within seconds, until you resume it. The developer and admins are told why. Use it for a suspected compromise.</p>
                <div className="toolbar">
                  <input placeholder="Reason (the developer sees it)" value={reason} onChange={(e) => { setReason(e.target.value); setStopArmed(false); }} aria-label="Reason" />
                  <button className="danger" disabled={!reason.trim()} onClick={() => stopArmed ? contain("stop") : setStopArmed(true)}>{stopArmed ? "Confirm stop" : "Stop agents"}</button>
                </div>
              </>
            )}
            <h2>Revoke</h2>
            <p className="sub">Revoking stops this device's token at once. Its agents fall back to local decisions until it is enrolled again with owlid login.</p>
            <button className="danger" onClick={revoke}>{armed ? "Confirm revoke" : "Revoke device"}</button>
            <ErrorNote error={err} />
          </>
        )}
      </Drawer>
    </>
  );
}
