// Shared UI primitives: line icons (no emoji), pills, cards, drawer, states.
import { useEffect, useRef, type ReactNode } from "react";

const paths: Record<string, string> = {
  overview: "M3 13h8V3H3zM13 21h8V11h-8zM3 21h8v-6H3zM13 3v6h8V3z",
  requests: "M4 6h16M4 12h16M4 18h10",
  devices: "M4 5h16v11H4zM8 20h8M12 16v4",
  team: "M16 19v-1a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v1M9 10a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM22 19v-1a4 4 0 0 0-3-3.9M16 2.1a4 4 0 0 1 0 7.8",
  policy: "M12 3l8 3v6c0 5-3.4 8-8 9-4.6-1-8-4-8-9V6z",
  tools: "M14.7 6.3a4 4 0 0 0-5.4 5.4L3 18v3h3l6.3-6.3a4 4 0 0 0 5.4-5.4l-2.5 2.5-2.5-2.5z",
  docs: "M4 4h11l5 5v11H4zM15 4v5h5M8 13h8M8 17h6",
  knowledge: "M4 5a2 2 0 0 1 2-2h12v16H6a2 2 0 0 0-2 2zM4 19V5M8 7h6M8 11h6",
  notifications: "M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9M10.3 21a1.94 1.94 0 0 0 3.4 0",
  close: "M6 6l12 12M18 6L6 18",
  external: "M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5",
  copy: "M9 9h11v11H9zM5 15H4V4h11v1",
  security: "M12 3l8 3v6c0 5-3.4 8-8 9-4.6-1-8-4-8-9V6zM12 8v5M12 16.5v.01",
  reports: "M4 20V10M10 20V4M16 20v-7M22 20H2",
};

export function Icon({ name, size = 18 }: { name: keyof typeof paths | string; size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"
      strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d={paths[name] ?? ""} />
    </svg>
  );
}

export function Pill({ tone, children }: { tone: string; children: ReactNode }) {
  return <span className={`pill ${tone}`}>{children}</span>;
}

export function Stat({ label, value, hint }: { label: string; value: ReactNode; hint?: string }) {
  return (
    <div className="card stat">
      <div className="label">{label}</div>
      <div className="value">{value}</div>
      {hint && <div className="hint">{hint}</div>}
    </div>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="empty">{children}</div>;
}

export function ErrorNote({ error }: { error: unknown }) {
  if (!error) return null;
  return <p className="err" role="alert">{sentence(error instanceof Error ? error.message : String(error))}</p>;
}

// sentence capitalizes a server message and ends it with a period.
export function sentence(m: string): string {
  m = m.trim();
  if (!m) return m;
  m = m[0].toUpperCase() + m.slice(1);
  return /[.!?]$/.test(m) ? m : m + ".";
}

// LinkButton is a link styled as a button (never a button inside a link).
export function LinkButton({ href, primary, children }: { href: string; primary?: boolean; children: ReactNode }) {
  return <a className={`button ${primary ? "primary" : ""}`} href={href}>{children}</a>;
}

// Drawer is the right-side panel for details and forms (no modals).
export function Drawer({ title, open, onClose, children }: { title: string; open: boolean; onClose: () => void; children: ReactNode }) {
  const panel = useRef<HTMLElement>(null);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);
  useEffect(() => {
    if (!open) return;
    const back = document.activeElement as HTMLElement | null;
    panel.current?.focus();
    return () => back?.focus?.();
  }, [open]);
  return (
    <>
      <div className={`scrim ${open ? "open" : ""}`} onClick={onClose} />
      <aside ref={panel} tabIndex={-1} className={`drawer ${open ? "open" : ""}`} role="dialog" aria-modal="true" aria-label={title} aria-hidden={!open} inert={!open}>
        <div className="drawer-head">
          <h2>{title}</h2>
          <button className="ghost icon" onClick={onClose} aria-label="Close"><Icon name="close" /></button>
        </div>
        {open && <div className="drawer-body">{children}</div>}
      </aside>
    </>
  );
}

export function Fields({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl>
      {rows.filter(([, v]) => v !== "" && v != null).map(([k, v]) => (
        <div key={k} className="field"><dt>{k}</dt><dd>{v}</dd></div>
      ))}
    </dl>
  );
}

export const tierTone = (t: string) => ({ critical: "deny", high: "deny", medium: "ask", low: "park" })[t] ?? "";
export const statusTone = (s: string) => ({ approved: "allow", denied: "deny", open: "accent", expired: "muted", closed: "muted" })[s] ?? "";
