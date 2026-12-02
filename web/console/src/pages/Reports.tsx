import { useState } from "react";
import { useLoad } from "../App";
import { post, type Overview } from "../api";
import { Empty, ErrorNote, Stat } from "../ui";

interface Line { name: string; total: number; auto: number; lead: number; human: number; denied: number; near_miss: number; autonomy: number }
interface ReportResp { report: { from: string; to: string; totals: Line; repos: Line[]; days: Line[]; findings: number }; settings: { enabled: boolean } }

const pct = (x: number) => `${Math.round(x * 100)}%`;

export function ReportsPage() {
  const [days, setDays] = useState("7");
  const { data, error, reload } = useLoad<ReportResp>("/api/console/reports?days=" + days, 60000);
  const { data: o } = useLoad<Overview>("/api/console/overview");
  const [err, setErr] = useState<unknown>();
  const admin = o?.me.role === "admin";
  if (error) return <ErrorNote error={error} />;
  if (!data) return <Empty>Loading...</Empty>;
  const { report: r, settings } = data;
  const t = r.totals;
  const toggle = () => post("/api/console/reports", { enabled: !settings.enabled }).then(reload, setErr);
  return (
    <>
      <h1>Reports</h1>
      <p className="sub">How often your agents ran without interrupting anyone, and what was stopped, per repository. Devices send daily counts only (no commands or paths); nothing here is per person.</p>
      <div className="toolbar">
        <select value={days} onChange={(e) => setDays(e.target.value)} aria-label="Period">
          <option value="7">last 7 days</option><option value="30">last 30 days</option><option value="90">last 90 days</option>
        </select>
        <span className="count">{r.from} to {r.to}</span>
        {admin && <button onClick={toggle}>{settings.enabled ? "Turn reports off" : "Turn reports on"}</button>}
      </div>
      <ErrorNote error={err} />
      {!settings.enabled && <div className="card banner" style={{ marginBottom: 16 }}><span>Reports are off: devices do not send counts.</span></div>}
      {t.total === 0 ? <Empty>No activity reported for this period yet. Devices send their counts every hour.</Empty> : (
        <>
          <div className="cards">
            <Stat label="Agent actions" value={t.total.toLocaleString()} hint={`${t.human.toLocaleString()} asked a person`} />
            <Stat label="Ran without interrupting" value={pct(t.autonomy)} hint={`lead agent settled ${t.lead.toLocaleString()}`} />
            <Stat label="Blocked" value={t.denied.toLocaleString()} hint="by the rules" />
            <Stat label="Near misses" value={t.near_miss.toLocaleString()} hint={`${r.findings} security findings`} />
          </div>
          <h2>By repository</h2>
          <div className="tablewrap">
            <table>
              <thead><tr><th>Repository</th><th className="num">Actions</th><th className="num">Ran alone</th><th className="num">Lead agent</th><th className="num">Asked</th><th className="num">Blocked</th><th className="num">Near misses</th></tr></thead>
              <tbody>
                {r.repos.map((x) => (
                  <tr key={x.name}>
                    <td className="mono">{x.name}</td>
                    <td className="num">{x.total.toLocaleString()}</td>
                    <td className="num">{pct(x.autonomy)}</td>
                    <td className="num">{x.lead.toLocaleString()}</td>
                    <td className="num">{x.human.toLocaleString()}</td>
                    <td className="num">{x.denied.toLocaleString()}</td>
                    <td className="num">{x.near_miss ? <strong className="err">{x.near_miss}</strong> : 0}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <h2>By day</h2>
          <div className="card">
            {r.days.map((d) => (
              <div className="barrow" key={d.name}>
                <span>{d.name}</span>
                <div className="bar" title={`${pct(d.autonomy)} ran without interrupting`}><span style={{ width: `${d.autonomy * 100}%` }} /></div>
                <span className="num">{pct(d.autonomy)} of {d.total.toLocaleString()}</span>
              </div>
            ))}
          </div>
          <p className="sub" style={{ marginTop: 12 }}>"Ran without interrupting" is actions allowed by the rules or settled by the lead agent, out of those not blocked. Admins get this summary every Monday.</p>
        </>
      )}
    </>
  );
}
