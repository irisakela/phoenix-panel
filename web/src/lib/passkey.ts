import type { LoginResult } from './auth'
import { api } from './api'
import { ensureSession, request } from './http'

// WebAuthn sends binary fields as ArrayBuffers; the server speaks base64url.

function fromB64url(s: string): ArrayBuffer {
  const pad = '='.repeat((4 - (s.length % 4)) % 4)
  const bin = atob((s + pad).replace(/-/g, '+').replace(/_/g, '/'))
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out.buffer
}

function toB64url(buf: ArrayBuffer | null | undefined): string | undefined {
  if (!buf) return undefined
  const bytes = new Uint8Array(buf)
  let bin = ''
  for (const b of bytes) bin += String.fromCharCode(b)
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

interface Descriptor {
  id: string
  type: string
  transports?: string[]
}

type CreationJSON = Omit<PublicKeyCredentialCreationOptions, 'challenge' | 'user' | 'excludeCredentials'> & {
  challenge: string
  user: { id: string; name: string; displayName: string }
  excludeCredentials?: Descriptor[]
}

type RequestJSON = Omit<PublicKeyCredentialRequestOptions, 'challenge' | 'allowCredentials'> & {
  challenge: string
  allowCredentials?: Descriptor[]
}

/** Whether this browser can use passkeys at all. */
export function passkeysSupported(): boolean {
  return typeof window !== 'undefined' && 'PublicKeyCredential' in window && !!navigator.credentials
}

function descriptors(list?: Descriptor[]): PublicKeyCredentialDescriptor[] | undefined {
  return list?.map((d) => ({ ...d, type: 'public-key', id: fromB64url(d.id), transports: d.transports as AuthenticatorTransport[] | undefined }))
}

/** Turns the browser's credential into the JSON WebAuthn servers expect. */
function credentialJSON(c: PublicKeyCredential) {
  const r = c.response as AuthenticatorAttestationResponse & AuthenticatorAssertionResponse
  const response: Record<string, unknown> = { clientDataJSON: toB64url(r.clientDataJSON) }
  if ('attestationObject' in r && r.attestationObject) {
    response.attestationObject = toB64url(r.attestationObject)
    response.transports = typeof r.getTransports === 'function' ? r.getTransports() : []
  } else {
    response.authenticatorData = toB64url(r.authenticatorData)
    response.signature = toB64url(r.signature)
    response.userHandle = toB64url(r.userHandle)
  }
  return {
    id: c.id,
    rawId: toB64url(c.rawId),
    type: c.type,
    authenticatorAttachment: c.authenticatorAttachment ?? undefined,
    clientExtensionResults: c.getClientExtensionResults(),
    response,
  }
}

/** Creates a passkey for the signed-in account and saves it under name. */
export async function addPasskey(name: string): Promise<void> {
  const { data: o } = await api.post<{ data: CreationJSON }>('/api/phoenix/account/passkeys/options')
  const publicKey: PublicKeyCredentialCreationOptions = {
    ...o,
    challenge: fromB64url(o.challenge),
    user: { ...o.user, id: fromB64url(o.user.id) },
    excludeCredentials: descriptors(o.excludeCredentials),
  }
  const cred = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null
  if (!cred) throw new Error('cancelled')
  await api.post('/api/phoenix/account/passkeys', { name, credential: credentialJSON(cred) })
}

/** Signs in with a passkey the browser or phone offers. */
export async function signInWithPasskey(): Promise<LoginResult> {
  await ensureSession()
  const { data: o } = await request<{ data: RequestJSON }>('POST', '/auth/passkey/options')
  const publicKey: PublicKeyCredentialRequestOptions = {
    ...o,
    challenge: fromB64url(o.challenge),
    allowCredentials: descriptors(o.allowCredentials),
  }
  const cred = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null
  if (!cred) throw new Error('cancelled')
  const res = await request<{ data: LoginResult }>('POST', '/auth/passkey', credentialJSON(cred))
  return res.data
}

/** True for the error a browser throws when the person closes the prompt. */
export function isCancelled(e: unknown): boolean {
  return e instanceof DOMException ? e.name === 'NotAllowedError' || e.name === 'AbortError' : e instanceof Error && e.message === 'cancelled'
}
