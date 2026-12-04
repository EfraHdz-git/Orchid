import { useLoad } from "../App";
import { ago } from "../api";
import { Empty } from "../ui";

interface Lease { device: string; person: string; server: string; session: string; issued: string; expires: string }

// Leases lists the company tool credentials lent to machines: each one for
// an agent session, for 15 minutes. Stopped machines get none.
export function Leases() {
  const { data } = useLoad<Lease[]>("/api/console/leases", 30000);
  const now = Date.now();
  return (
    <>
      <h2>Credential leases</h2>
      <p className="sub">Machines never keep company tool credentials. A daemon borrows one when an agent session uses the tool, for 15 minutes, then forgets it. A stopped machine, an offboarded person or a role that lost the tool gets no new lease.</p>
      {!data ? null : data.length === 0 ? <Empty>No credentials lent yet.</Empty> : (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Server</th><th>Person</th><th>Machine</th><th>Agent session</th><th>Issued</th><th style={{ textAlign: "right" }}>Status</th></tr></thead>
            <tbody>
              {data.map((l, i) => (
                <tr key={i}>
                  <td className="nowrap">{l.server}</td>
                  <td className="nowrap">{l.person}</td>
                  <td className="nowrap">{l.device}</td>
                  <td className="mono">{l.session.length > 20 ? l.session.slice(0, 18) + "..." : l.session}</td>
                  <td className="nowrap count">{ago(l.issued)}</td>
                  <td className="nowrap" style={{ textAlign: "right" }}><span className={`pill ${new Date(l.expires).getTime() > now ? "allow" : ""}`}>{new Date(l.expires).getTime() > now ? "active" : "expired"}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
