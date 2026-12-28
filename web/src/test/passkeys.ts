import { type Mock, vi } from 'vitest';

/**
 * A software authenticator for tests. Stubs navigator.credentials so the
 * WebAuthn ceremonies of @simplewebauthn/browser run against the MSW mock:
 * answers carry the challenge they answer, like a real authenticator's.
 */

function toB64url(data: ArrayBuffer | ArrayBufferView): string {
  const bytes =
    data instanceof ArrayBuffer
      ? new Uint8Array(data)
      : new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function fromB64url(s: string): ArrayBuffer {
  const b64 = s.replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4));
  return Uint8Array.from(bin, (c) => c.charCodeAt(0)).buffer;
}

function clientDataJSON(type: string, challenge: BufferSource): ArrayBuffer {
  const json = JSON.stringify({ type, challenge: toB64url(challenge), origin: location.origin });
  return new TextEncoder().encode(json).buffer as ArrayBuffer;
}

function credential(id: string, response: Record<string, unknown>) {
  return {
    id,
    rawId: fromB64url(id),
    type: 'public-key',
    authenticatorAttachment: 'platform',
    response,
    getClientExtensionResults: () => ({}),
  };
}

type Answer = ReturnType<typeof credential>;
type CreateFn = (o: { publicKey: PublicKeyCredentialCreationOptions }) => Promise<Answer>;
type GetFn = (o: { publicKey: PublicKeyCredentialRequestOptions }) => Promise<Answer>;

/** Stands in for window.PublicKeyCredential, which only has to exist. */
class FakePublicKeyCredential {}

export interface FakeAuthenticator {
  /** Makes a credential the authenticator holds, as if bound earlier; returns its id. */
  register(): string;
  /** The next prompt is dismissed by the user. */
  cancelNext(): void;
  create: Mock<CreateFn>;
  get: Mock<GetFn>;
}

export function stubPasskeys(): FakeAuthenticator {
  const held: string[] = [];
  let cancel = false;
  const newId = () => toB64url(crypto.getRandomValues(new Uint8Array(16)));
  const dismissed = () => {
    cancel = false;
    return new DOMException('The operation either timed out or was not allowed.', 'NotAllowedError');
  };

  const create = vi.fn<CreateFn>(async ({ publicKey }) => {
    if (cancel) throw dismissed();
    const id = newId();
    held.push(id);
    return credential(id, {
      clientDataJSON: clientDataJSON('webauthn.create', publicKey.challenge),
      attestationObject: new Uint8Array([0xa0]).buffer,
      getTransports: () => ['internal'],
    });
  });

  const get = vi.fn<GetFn>(async ({ publicKey }) => {
    if (cancel) throw dismissed();
    const allowed = (publicKey.allowCredentials ?? []).map((c) => toB64url(c.id));
    // Without a list the site takes any credential it finds here.
    const id = allowed.length ? held.find((x) => allowed.includes(x)) : held[0];
    if (!id) throw dismissed();
    return credential(id, {
      clientDataJSON: clientDataJSON('webauthn.get', publicKey.challenge),
      authenticatorData: new Uint8Array(37).buffer,
      signature: new Uint8Array(64).buffer,
      userHandle: null,
    });
  });

  vi.stubGlobal('PublicKeyCredential', FakePublicKeyCredential);
  Object.defineProperty(navigator, 'credentials', { value: { create, get }, configurable: true });

  return {
    register() {
      const id = newId();
      held.push(id);
      return id;
    },
    cancelNext() {
      cancel = true;
    },
    create,
    get,
  };
}
