import { useEffect, useState } from "react";
import { useLoad } from "../App";
import { post } from "../api";
import { ErrorNote, LinkButton } from "../ui";

interface OTel { enabled: boolean; endpoint: string; headers?: Record<string, string> }

// Exports: the company's OpenTelemetry collector, and a signed download of
// requests, decisions and findings for auditors (admins only).
export function Exports() {
  const { data, reload } = useLoad<OTel>("/api/console/otel");
  const [f, setF] = useState({ enabled: false, endpoint: "", header: "", value: "" });
  const [err, setErr] = useState<unknown>();
  const [saved, setSaved] = useState(false);
  useEffect(() => {
    if (!data) return;
    const [h, v] = Object.entries(data.headers ?? {})[0] ?? ["", ""];
    setF({ enabled: data.enabled, endpoint: data.endpoint, header: h, value: v });
  }, [data]);
  const save = async () => {
    try {
      await post("/api/console/otel", { enabled: f.enabled, endpoint: f.endpoint.trim(), headers: f.header ? { [f.header.trim()]: f.value } : {} });
      setErr(undefined); setSaved(true); reload();
    } catch (e) { setErr(e); }
  };
  return (
    <>
      <h2>Exports</h2>
      <div className="card form" style={{ marginBottom: 12 }}>
        <strong>OpenTelemetry</strong>
        <p className="sub" style={{ margin: 0 }}>Requests, decisions and security findings as OTLP log records (HTTP, JSON) to your collector, for your observability or SIEM stack. Actions are redacted.</p>
        <label className="count" style={{ display: "flex", gap: 8, alignItems: "center" }}>
          <input type="checkbox" checked={f.enabled} onChange={(e) => setF({ ...f, enabled: e.target.checked })} /> Send to a collector
        </label>
        <input placeholder="https://otel.internal:4318/v1/logs" value={f.endpoint} onChange={(e) => setF({ ...f, endpoint: e.target.value })} aria-label="Collector endpoint" />
        <div className="toolbar" style={{ margin: 0 }}>
          <input placeholder="Header (optional), e.g. Authorization" value={f.header} onChange={(e) => setF({ ...f, header: e.target.value })} aria-label="Header name" />
          <input placeholder="Value" type="password" value={f.value} onChange={(e) => setF({ ...f, value: e.target.value })} aria-label="Header value" />
        </div>
        <div><button className="primary" onClick={save}>Save</button> {saved && <span className="ok">Saved.</span>}</div>
        <ErrorNote error={err} />
      </div>
      <div className="card banner">
        <span><strong>Signed export</strong> <span className="count">Requests, decisions and findings of the last 30 days as JSON lines, signed with the hub key. Check it offline: owlid audit verify-export FILE.</span></span>
        <LinkButton href="/api/console/export?days=30">Download</LinkButton>
      </div>
    </>
  );
}
