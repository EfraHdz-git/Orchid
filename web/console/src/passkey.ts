// Passkey signing in the console (WebAuthn get), the same encoding as the
// hub's own pages: options and results use base64url fields.
const dec = (s: string) =>
  Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(s.length / 4) * 4, "=")), (c) => c.charCodeAt(0)).buffer;
const enc = (buf: ArrayBuffer) =>
  btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");

type Options = { publicKey: { challenge: string; allowCredentials?: { id: string }[] } & Record<string, unknown> };

export async function signWithPasskey(options: Options): Promise<unknown> {
  const pk = { ...options.publicKey } as unknown as PublicKeyCredentialRequestOptions & { challenge: string };
  const publicKey = {
    ...pk,
    challenge: dec(options.publicKey.challenge),
    allowCredentials: (options.publicKey.allowCredentials ?? []).map((c) => ({ ...c, id: dec(c.id) })),
  } as PublicKeyCredentialRequestOptions;
  const cred = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null;
  if (!cred) throw new Error("no passkey was used");
  const r = cred.response as AuthenticatorAssertionResponse;
  return {
    id: cred.id, rawId: enc(cred.rawId), type: cred.type, clientExtensionResults: cred.getClientExtensionResults(),
    response: { clientDataJSON: enc(r.clientDataJSON), authenticatorData: enc(r.authenticatorData), signature: enc(r.signature),
      userHandle: r.userHandle ? enc(r.userHandle) : undefined },
  };
}
