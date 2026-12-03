import { useState } from "react";
import { useLoad } from "../App";
import { post } from "../api";
import { signWithPasskey } from "../passkey";
import { Drawer, ErrorNote } from "../ui";

interface Prof { role: string; yaml: string; team: boolean; revision?: number; signer?: string }

// The company's own profile for a role: edit the YAML, publish it signed
// with the admin's passkey; devices accept only admin-signed profiles.
export function ProfileEditor({ role, onPublished }: { role: string; onPublished: () => void }) {
  const { data, reload } = useLoad<Prof[]>("/api/console/profiles");
  const cur = data?.find((p) => p.role === role);
  const [open, setOpen] = useState(false);
  const [yaml, setYaml] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<unknown>();
  const [note, setNote] = useState("");
  const publish = async () => {
    setBusy(true);
    try {
      const begin = await post<{ unchanged?: boolean; ceremony?: string; options?: Parameters<typeof signWithPasskey>[0] }>(`/api/console/profiles/${role}/publish/begin`, { yaml });
      if (begin.unchanged) { setNote("No changes to publish."); return; }
      const assertion = await signWithPasskey(begin.options!);
      await post(`/api/console/profiles/${role}/publish/finish?ceremony=${encodeURIComponent(begin.ceremony!)}`, assertion);
      setNote("Signed and published. Devices pick it up within a minute."); setErr(undefined); reload(); onPublished();
    } catch (e) { setErr(e instanceof DOMException ? new Error("the passkey signature was cancelled") : e); }
    finally { setBusy(false); }
  };
  return (
    <>
      <span className="count">
        {cur?.team ? `${role}: company profile, revision ${cur.revision}, signed by ${cur.signer}` : `${role}: built-in profile`}
      </span>
      <button onClick={() => { setYaml(cur?.yaml ?? ""); setNote(""); setErr(undefined); setOpen(true); }}>Edit {role} profile</button>
      <Drawer title={`${role} profile`} open={open} onClose={() => setOpen(false)}>
        <p className="sub" style={{ marginTop: 0 }}>
          The company's policy for everyone whose role is {role}: the same YAML as a policy file (allow, route, route_tiers, two_person, disable, rules).
          It applies on top of the built-in pack, whose critical rules cannot be relaxed. Publishing asks for your passkey; devices refuse anything an admin did not sign.
        </p>
        <textarea className="mono" style={{ width: "100%", minHeight: 360 }} value={yaml} onChange={(e) => setYaml(e.target.value)} aria-label="Profile YAML" spellCheck={false} />
        <p style={{ marginTop: 12 }}><button className="primary" disabled={busy} onClick={publish}>{busy ? "Signing..." : "Sign and publish"}</button> {note && <span className="ok">{note}</span>}</p>
        <ErrorNote error={err} />
      </Drawer>
    </>
  );
}
