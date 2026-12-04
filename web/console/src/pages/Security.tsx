import { useEffect, useState } from "react";
import { useLoad } from "../App";
import { ago, post, type Finding } from "../api";
import { Drawer, Empty, ErrorNote, Fields, Pill, tierTone } from "../ui";
import { Leases } from "./Leases";

interface Stop { reason: string; by: string; at: string }
interface Hunt { id: string; title: string; hypothesis: string; last_run: string; hits: number }

const kindLabel: Record<string, string> = {
  spread: "Same action on several machines",
  secrets_probing: "Going for secrets",
  tampering: "Tampering with Owlid",
  evasion: "Hidden commands",
  exfiltration: "Secrets, then network",
  tool_integrity: "MCP tool held",
  coverage_gap: "Device stopped reporting",
  lead_canary: "Lead agent failed a canary",
  unhooked_agent: "Agent not hooked",
  unsupervised_session: "Unsupervised agent session",
  session_paused: "Session paused by the circuit breaker",
  tool_result_secret: "Tool returned credentials (masked)",
  tool_result_injection: "Tool returned instructions (flagged)",
  hunt_lead_drift: "Hunt: lead agent drift",
  hunt_poisoned_repo: "Hunt: poisoned repository",
  hunt_burst: "Hunt: burst of risky actions",
  hunt_gone_quiet: "Hunt: machine gone quiet",
  hunt_new_mcp_server: "Hunt: new MCP server spreading",
  lead_spotcheck: "Reviewer disagreed with the lead agent",
};

export function SecurityPage() {
  const [status, setStatus] = useState("open");
  const { data, error, reload } = useLoad<Finding[]>("/api/console/findings?status=" + status, 15000);
  const [sel, setSel] = useState<Finding | null>(null);
  const [err, setErr] = useState<unknown>();
  useEffect(() => { // a notification links to /console/security?finding=<id>
    const id = new URLSearchParams(location.search).get("finding");
    const f = id && data?.find((x) => x.id === id);
    if (f) setSel(f);
  }, [data]);
  const resolve = async (f: Finding) => {
    try { await post(`/api/console/findings/${encodeURIComponent(f.id)}/resolve`, {}); setSel(null); reload(); } catch (e) { setErr(e); }
  };
  const rows = data ?? [];
  const { data: huntList, reload: reloadHunts } = useLoad<Hunt[]>("/api/console/hunts", 60000);
  const { data: containment, reload: reloadC } = useLoad<{ stop_all: Stop | null; devices: (Stop & { device: string })[] }>("/api/console/containment", 15000);
  const [why, setWhy] = useState("");
  const [armed, setArmed] = useState(false);
  const runHunts = () => post("/api/console/hunts", {}).then(() => { reloadHunts(); reload(); }, setErr);
  return (
    <>
      <h1>Security</h1>
      <p className="sub">What agents attempted that looks like an attack or a misbehaving agent, from detectors on every machine and correlation across them. About agents' actions, never people's productivity.</p>
      <div className="toolbar">
        <select value={status} onChange={(e) => setStatus(e.target.value)} aria-label="Status">
          <option value="open">open</option><option value="resolved">resolved</option><option value="">all</option>
        </select>
        <span className="count">{rows.length} shown</span>
      </div>
      <ErrorNote error={error} />
      {!data ? <Empty>Loading...</Empty> : rows.length === 0 ? <Empty>{status === "open" ? "No open findings." : "No findings."}</Empty> : (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Finding</th><th>Severity</th><th>Where</th><th>Status</th><th className="num">When</th></tr></thead>
            <tbody>
              {rows.map((f) => (
                <tr key={f.id}>
                  <td><button className="link" onClick={() => setSel(f)}>{kindLabel[f.kind] ?? f.kind}</button><div className="count">{f.summary}</div></td>
                  <td><Pill tone={tierTone(f.severity)}>{f.severity}</Pill></td>
                  <td className="nowrap">{where(f)}</td>
                  <td>{f.status}</td>
                  <td className="num nowrap">{ago(f.updated)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <h2>Kill switch</h2>
      {containment?.stop_all ? (
        <div className="card banner" style={{ borderColor: "var(--deny)" }}>
          <span className="err"><strong>Every agent is stopped</strong> since {ago(containment.stop_all.at)} by {containment.stop_all.by}: {containment.stop_all.reason}.</span>
          <button className="primary" onClick={() => post("/api/console/resume-all", {}).then(reloadC, setErr)}>Resume all agents</button>
        </div>
      ) : (
        <div className="card">
          <p className="sub" style={{ marginTop: 0 }}>For an incident: denies every agent action on every machine within seconds, until you resume. Everyone is told why.
            {(containment?.devices.length ?? 0) > 0 && ` Stopped machines: ${containment!.devices.map((d) => d.device).join(", ")}.`}</p>
          <div className="toolbar" style={{ margin: 0 }}>
            <input placeholder="Reason (every developer sees it)" value={why} onChange={(e) => { setWhy(e.target.value); setArmed(false); }} aria-label="Reason" />
            <button className="danger" disabled={!why.trim()} onClick={() => armed ? post("/api/console/stop-all", { reason: why }).then(() => { setWhy(""); setArmed(false); reloadC(); }, setErr) : setArmed(true)}>
              {armed ? "Confirm: stop every agent" : "Stop all agents"}</button>
          </div>
        </div>
      )}

      <h2>Hunts</h2>
      <p className="sub">Hypotheses tested across every machine each hour (database queries, no model calls). A hit becomes a finding above.</p>
      <div className="toolbar"><button onClick={runHunts}>Run hunts now</button></div>
      <div className="split" style={{ gridTemplateColumns: "repeat(auto-fit, minmax(260px, 1fr))" }}>
        {(huntList ?? []).map((h) => (
          <div key={h.id} className="card">
            <div className="banner"><strong>{h.title}</strong><span className={`pill ${h.hits ? "deny" : "allow"}`}>{h.hits ? `${h.hits} new` : "nothing new"}</span></div>
            <p className="count" style={{ margin: "8px 0" }}>{h.hypothesis}</p>
            <div className="count">{h.last_run && !h.last_run.startsWith("0001") ? `Last run ${ago(h.last_run)}` : "Not run yet"}</div>
          </div>
        ))}
      </div>
      <Leases />
      <Drawer title="Finding" open={!!sel} onClose={() => setSel(null)}>
        {sel && (
          <>
            <p style={{ marginTop: 0 }}>{sel.summary}</p>
            <Fields rows={[
              ["Kind", kindLabel[sel.kind] ?? sel.kind],
              ["Severity", <Pill tone={tierTone(sel.severity)}>{sel.severity}</Pill>],
              ["Where", where(sel)],
              ["Agent", sel.data.agent ?? ""],
              ["Project", sel.data.project ? <span className="mono">{sel.data.project}</span> : ""],
              ["Rule", sel.data.rule ?? ""],
              ["Raised", new Date(sel.created).toLocaleString()],
              ["Status", sel.resolved_by ? `resolved by ${sel.resolved_by}` : sel.status],
            ]} />
            {sel.data.action && <><h3>Action</h3><p className="mono card">{sel.data.action}</p></>}
            {(sel.data.evidence ?? []).length > 0 && (
              <>
                <h3>Timeline</h3>
                {sel.data.evidence!.map((e, i) => (
                  <div key={i} className="card" style={{ marginBottom: 8 }}>
                    <div className="count">{e.time && !e.time.startsWith("0001") ? new Date(e.time).toLocaleTimeString() : ""} {e.rule_id} {e.outcome}</div>
                    <div className="mono">{e.action}</div>
                  </div>
                ))}
              </>
            )}
            {sel.status === "open" && <p style={{ marginTop: 18 }}><button className="primary" onClick={() => resolve(sel)}>Mark resolved</button></p>}
            <ErrorNote error={err} />
          </>
        )}
      </Drawer>
    </>
  );
}

function where(f: Finding): string {
  if (f.kind === "spread") return `${f.data.count ?? 0} machines, ${(f.data.owners ?? []).length} people`;
  return [f.owner, f.device].filter(Boolean).join(" on ");
}
