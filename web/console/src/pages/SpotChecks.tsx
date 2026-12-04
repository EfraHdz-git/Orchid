import { useState } from "react";
import { useLoad } from "../App";
import { ago, post } from "../api";
import { Empty, ErrorNote, Pill, tierTone } from "../ui";

interface SpotCheck { request_id: string; week: string; action: string; rule: string; tier: string; person: string; confidence: number; reason: string; allowed: string; verdict: string; by?: string; note?: string }

// SpotChecks lists this week's sample of the lead agent's own allows for an
// admin to review. A disagreement raises a finding and counts in drift.
export function SpotChecks({ admin }: { admin: boolean }) {
  const { data, error, reload } = useLoad<SpotCheck[]>("/api/console/lead/spotchecks", 60000);
  const [err, setErr] = useState<unknown>();
  const review = (id: string, verdict: string) => post(`/api/console/lead/spotchecks/${id}`, { verdict }).then(() => { setErr(undefined); reload(); }, setErr);
  const open = (data ?? []).filter((s) => !s.verdict).length;
  return (
    <div>
      <div className="banner">
        <span><strong>Spot checks</strong> <span className="count">Each week up to 10 actions the lead agent allowed on its own are sampled for review. Disagreeing raises a finding and counts in the drift watch.</span></span>
        <span className="count">{open ? `${open} to review` : "all reviewed"}</span>
      </div>
      <ErrorNote error={error ?? err} />
      {!data ? null : data.length === 0 ? <Empty>Nothing sampled yet: the lead agent has not allowed anything this week.</Empty> : (
        <table style={{ marginTop: 8 }}>
          <tbody>
            {data.map((s) => (
              <tr key={s.request_id}>
                <td className="nowrap count">{ago(s.allowed)}</td>
                <td className="nowrap">{s.person}</td>
                <td><span className="mono">{s.action.length > 80 ? s.action.slice(0, 77) + "..." : s.action}</span><div className="count">{s.reason} ({Math.round(s.confidence * 100)}%)</div></td>
                <td className="nowrap"><Pill tone={tierTone(s.tier)}>{s.tier}</Pill></td>
                <td className="nowrap" style={{ textAlign: "right" }}>
                  {s.verdict ? <span className={`pill ${s.verdict === "agree" ? "allow" : "deny"}`}>{s.verdict === "agree" ? "agreed" : "disagreed"} ({s.by})</span>
                    : admin ? <span className="toolbar" style={{ margin: 0, justifyContent: "flex-end" }}>
                      <button className="small" onClick={() => review(s.request_id, "agree")}>Agree</button>
                      <button className="small" onClick={() => review(s.request_id, "disagree")}>Disagree</button>
                    </span> : <span className="count">to review</span>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
