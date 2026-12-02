import { useCallback, useEffect, useState } from "react";
import { api, type Overview } from "./api";
import { Icon } from "./ui";
import { OverviewPage } from "./pages/Overview";
import { RequestsPage } from "./pages/Requests";
import { DevicesPage } from "./pages/Devices";
import { TeamPage } from "./pages/Team";
import { PolicyPage } from "./pages/Policy";
import { NotificationsPage } from "./pages/Notifications";
import { ToolsPage } from "./pages/Tools";
import { DocsPage } from "./pages/Docs";
import { KnowledgePage } from "./pages/Knowledge";
import { SecurityPage } from "./pages/Security";
import { ReportsPage } from "./pages/Reports";

const pages = [
  { id: "overview", label: "Overview", el: () => <OverviewPage /> },
  { id: "requests", label: "Requests", el: () => <RequestsPage /> },
  { id: "reports", label: "Reports", el: () => <ReportsPage /> },
  { id: "devices", label: "Devices", el: () => <DevicesPage /> },
  { id: "team", label: "Team", el: () => <TeamPage /> },
  { id: "tools", label: "Tools", el: () => <ToolsPage /> },
  { id: "docs", label: "Docs", el: () => <DocsPage /> },
  { id: "knowledge", label: "Knowledge", el: () => <KnowledgePage /> },
  { id: "security", label: "Security", el: () => <SecurityPage /> },
  { id: "notifications", label: "Notifications", el: () => <NotificationsPage /> },
  { id: "policy", label: "Policy", el: () => <PolicyPage /> },
] as const;

function current(): string {
  const id = location.pathname.replace(/^\/console\/?/, "").split("/")[0];
  return pages.some((p) => p.id === id) ? id : "overview";
}

// useLoad fetches path, refreshing every `every` ms (0: once).
export function useLoad<T>(path: string, every = 0): { data?: T; error?: unknown; reload: () => void } {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<unknown>();
  const reload = useCallback(() => {
    api<T>(path).then((d) => { setData(d); setError(undefined); }, setError);
  }, [path]);
  useEffect(() => {
    reload();
    if (!every) return;
    const t = setInterval(reload, every);
    return () => clearInterval(t);
  }, [reload, every]);
  return { data, error, reload };
}

export function App() {
  const [page, setPage] = useState(current);
  const { data: me } = useLoad<Overview>("/api/console/overview");
  useEffect(() => {
    const onPop = () => setPage(current());
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  const go = (id: string) => {
    history.pushState(null, "", "/console/" + (id === "overview" ? "" : id));
    window.dispatchEvent(new PopStateEvent("popstate")); // pages with sub-paths (docs, knowledge) re-read the URL
    setPage(id);
  };
  const active = pages.find((p) => p.id === page) ?? pages[0];
  useEffect(() => { // on phones the nav scrolls sideways: keep the current page in view
    document.querySelector(".side .nav.on")?.scrollIntoView({ block: "nearest", inline: "center" });
  }, [page]);
  return (
    <div className="shell">
      <nav className="side" aria-label="Sections">
        <div className="brand"><img src="/assets/favicon.svg" alt="" /><span>owlid</span></div>
        {pages.filter((p) => p.id !== "security" || me?.me.role === "admin" || me?.me.groups?.includes("security")).map((p) => (
          <button key={p.id} className={`nav ${p.id === page ? "on" : ""}`} aria-current={p.id === page ? "page" : undefined} onClick={() => go(p.id)}>
            <Icon name={p.id} /> {p.label}
          </button>
        ))}
        <a className="nav" href="/">
          <Icon name="external" /> Approvals
        </a>
        <div className="side-foot">{me ? `${me.me.display} · ${me.me.role}` : ""}</div>
      </nav>
      <main>{active.el()}</main>
    </div>
  );
}
