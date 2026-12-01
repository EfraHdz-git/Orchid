import { useEffect, useState, type ReactNode } from "react";
import { useLoad } from "../App";
import { type Catalog, type CatalogServer, type CatalogTool } from "../api";
import { Empty, ErrorNote, Icon, Pill } from "../ui";

// Docs: one page per company MCP server the person can use, in the style of
// a product documentation site: what it is, quick start, examples (prompt
// and what you get back), and a reference of every tool and its parameters.

const authText: Record<string, string> = {
  none: "No credentials needed.",
  shared: "Uses the company's credentials, held by Owlid. You do not need a token.",
  personal: "Uses your own token, held encrypted by Owlid.",
};

function fromPath(): string {
  return decodeURIComponent(location.pathname.replace(/^\/console\/docs\/?/, "").split("/")[0] ?? "");
}

function glob(g: string, name: string): boolean {
  if (g === "") return name === "";
  if (g[0] === "*") return [...Array(name.length + 1).keys()].some((i) => glob(g.slice(1), name.slice(i)));
  if (name === "") return false;
  return (g[0] === "?" || g[0] === name[0]) && glob(g.slice(1), name.slice(1));
}

function Code({ children, label }: { children: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="code">
      <div className="code-head"><span>{label ?? ""}</span>
        <button className="ghost small" onClick={() => navigator.clipboard.writeText(children).then(() => setCopied(true))}>
          <Icon name="copy" size={14} /> {copied ? "Copied" : "Copy"}</button>
      </div>
      <pre>{children}</pre>
    </div>
  );
}

type Param = { name: string; type: string; required: boolean; description: string };
type Schema = { type?: string | string[]; description?: string; enum?: unknown[]; items?: Schema; anyOf?: Schema[]; oneOf?: Schema[] };

// typeOf describes a JSON schema type: "string", "string[]", "string | string[]".
function typeOf(p: Schema): string {
  const alt = p.anyOf ?? p.oneOf;
  if (alt?.length) return alt.map(typeOf).join(" | ");
  const t = Array.isArray(p.type) ? p.type.join(" | ") : p.type;
  if (t === "array") return (p.items ? typeOf(p.items) : "any") + "[]";
  return (t ?? "any") + (p.enum ? ` (${p.enum.join(", ")})` : "");
}

function params(t: CatalogTool): Param[] {
  const s = (t.input ?? {}) as { properties?: Record<string, Schema>; required?: string[] };
  return Object.entries(s.properties ?? {}).map(([name, p]) => ({
    name, required: (s.required ?? []).includes(name), type: typeOf(p), description: p.description ?? "",
  }));
}

function Section({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return <section id={id}><h2><a href={`#${id}`}>{title}</a></h2>{children}</section>;
}

function Article({ s }: { s: CatalogServer }) {
  const tools = s.tools.filter((t) => s.my_tools.some((g) => glob(g, t.name)));
  const examples = s.examples?.length ? s.examples
    : [{ prompt: `Use the ${s.title} tools to help me with this task.`, result: "" }];
  const first = tools[0] ? `${s.name}__${tools[0].name}` : `${s.name}__<tool>`;
  return (
    <article className="docs-main">
      <div className="crumbs">Docs / Company tools / {s.title}</div>
      <h1>{s.title}</h1>
      <p className="lead">{s.description || `Company MCP server "${s.name}", available to your agents through Owlid.`}</p>
      <div className="toolbar">
        <Pill tone="allow">available to you</Pill>
        <span className="count">{tools.length ? `${tools.length} tool${tools.length === 1 ? "" : "s"} for your role` : "Its tools are listed by your agent (it runs on your machine)"}</span>
      </div>

      <Section id="quick-start" title="Quick start">
        <ol className="steps">
          <li><strong>Owlid is set up for your agents</strong> (once per machine). If your agent does not list {s.title} tools yet, run:
            <Code label="terminal">owlid mcp install claude-code</Code>
            <span className="count">Also: codex, cursor, antigravity. Open sessions pick up new company tools on their own.</span></li>
          <li><strong>Credentials.</strong> {authText[s.auth]}{s.auth === "personal" && !s.has_credential && <> <a href={`/console/tools?server=${encodeURIComponent(s.name)}`}>Add your token</a>.</>}</li>
          <li><strong>Ask your agent</strong> in plain language; it picks the right tool:
            <Code label="prompt">{examples[0].prompt}</Code></li>
        </ol>
      </Section>

      <Section id="examples" title="Examples">
        {examples.map((ex, i) => (
          <div key={i} className="example">
            <h3>Example {i + 1}</h3>
            <Code label="you ask">{ex.prompt}</Code>
            {ex.result
              ? <Code label="what you get">{ex.result}</Code>
              : <p className="count">Your agent calls a tool such as <span className="mono">{first}</span> and answers with what it returns.</p>}
          </div>
        ))}
      </Section>

      <Section id="tools" title="Tools reference">
        {tools.length === 0 && <p className="sub">This server runs on your machine; its tools are listed by your agent. Your role gets tools matching <span className="mono">{s.my_tools.join(", ")}</span>.</p>}
        {tools.map((t) => {
          const ps = params(t);
          return (
            <div key={t.name} className="tool" id={`tool-${t.name}`}>
              <h3 className="mono">{s.name}__{t.name}</h3>
              <p>{t.description || "No description."}</p>
              {ps.length === 0 ? <p className="count">No parameters.</p> : (
                <div className="tablewrap">
                  <table>
                    <thead><tr><th>Parameter</th><th>Type</th><th>Required</th><th>Description</th></tr></thead>
                    <tbody>{ps.map((p) => (
                      <tr key={p.name}><td className="mono">{p.name}</td><td className="mono">{p.type}</td><td>{p.required ? "yes" : "no"}</td><td>{p.description}</td></tr>
                    ))}</tbody>
                  </table>
                </div>
              )}
            </div>
          );
        })}
      </Section>

      <Section id="rules" title="Approvals and limits">
        <p>Every call goes through Owlid's policy before it reaches {s.title}: most calls run at once, some ask a person first (you are told who and why), and every call is recorded. Your admins chose which of its tools your role gets; ask them if you need more.</p>
      </Section>
    </article>
  );
}

export function DocsPage() {
  const { data, error } = useLoad<Catalog>("/api/console/catalog");
  const [name, setName] = useState(fromPath);
  useEffect(() => {
    const onPop = () => setName(fromPath());
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  const mine = (data?.servers ?? []).filter((s) => s.status === "active" && s.my_tools.length > 0);
  const cur = mine.find((s) => s.name === name) ?? (name ? undefined : mine[0]);
  const go = (n: string) => { history.pushState(null, "", "/console/docs/" + encodeURIComponent(n)); setName(n); window.scrollTo(0, 0); };
  if (!data) return <><h1>Docs</h1>{error ? <ErrorNote error={error} /> : <Empty>Loading...</Empty>}</>;
  return (
    <div className="docs">
      <nav className="docs-nav" aria-label="Docs">
        <div className="docs-nav-title">Company tools</div>
        {mine.map((s) => (
          <button key={s.name} className={`nav ${cur?.name === s.name ? "on" : ""}`} aria-current={cur?.name === s.name ? "page" : undefined} onClick={() => go(s.name)}>{s.title}</button>
        ))}
        {mine.length === 0 && <span className="count">None for your role yet.</span>}
      </nav>
      {cur ? <Article s={cur} /> : <article className="docs-main"><h1>Docs</h1><Empty>{name ? `No company server "${name}" for your role.` : "Your company has not added tools for your role yet."}</Empty></article>}
      {cur && (
        <aside className="docs-toc" aria-label="On this page">
          <div className="docs-nav-title">On this page</div>
          <a href="#quick-start">Quick start</a><a href="#examples">Examples</a><a href="#tools">Tools reference</a><a href="#rules">Approvals and limits</a>
        </aside>
      )}
    </div>
  );
}
