import { useState } from "react";
import { useLoad } from "../App";
import { type PolicyRule } from "../api";
import { Empty, ErrorNote, Pill, tierTone } from "../ui";

const decisionTone = (d: string) => (d === "allow" ? "allow" : d === "deny" ? "deny" : "ask");

export function PolicyPage() {
  const { data, error } = useLoad<Record<string, PolicyRule[]>>("/api/console/policy");
  const names = data ? Object.keys(data).sort((a, b) => ["junior", "senior", "staff", "admin"].indexOf(a) - ["junior", "senior", "staff", "admin"].indexOf(b)) : [];
  const [profile, setProfile] = useState("junior");
  const [q, setQ] = useState("");
  const rules = (data?.[profile] ?? []).filter((r) => !q || (r.id + " " + r.message).toLowerCase().includes(q.toLowerCase()));
  return (
    <>
      <h1>Policy</h1>
      <p className="sub">What each profile's agents may do, as devices enforce it: the built-in pack merged with the profile, with routes to approvers. Read-only; teams change it in policy files under review.</p>
      <div className="toolbar">
        {names.map((n) => <button key={n} aria-pressed={n === profile} className={n === profile ? "primary" : ""} onClick={() => setProfile(n)}>{n}</button>)}
        <input type="search" placeholder="Search rules" value={q} onChange={(e) => setQ(e.target.value)} />
        <span className="count">{rules.length} rules</span>
      </div>
      <ErrorNote error={error} />
      {!data ? <Empty>Loading...</Empty> : rules.length === 0 ? <Empty>No rules match.</Empty> : (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Rule</th><th>Decision</th><th>Risk</th><th>Approvers</th><th>Why</th></tr></thead>
            <tbody>
              {rules.map((r) => (
                <tr key={r.id}>
                  <td className="mono nowrap">{r.id}</td>
                  <td><Pill tone={decisionTone(r.decision)}>{r.decision}</Pill></td>
                  <td><Pill tone={tierTone(r.tier)}>{r.tier}</Pill></td>
                  <td className="nowrap">{(r.approvers ?? []).join(", ") || "-"}</td>
                  <td>{r.message}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
