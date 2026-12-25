import { refusal } from './refusal.js'

/** The endpoint as configured, and the URL the platform makes of it, which every answer must name. */
export interface Endpoint {
  readonly text: string
  readonly href: string
}

const OCTET = /^(?:0|[1-9][0-9]{0,2})$/

/** `127.0.0.0/8` written as four decimal octets, or `[::1]`: a literal loopback address, never a name. */
function loopbackLiteral(host: string): boolean {
  if (host === '[::1]') return true
  const parts = host.split('.')
  return parts.length === 4 && parts[0] === '127' && parts.every(part => OCTET.test(part) && Number(part) <= 255)
}

/**
 * The endpoint rule (ADR-0034 §3): `https`, or `http` to a literal loopback address only; no user
 * information, query or fragment; visible ASCII only, so the text is the one the platform reads.
 * `http://localhost` is refused: a name is resolved by the platform, and the helper cannot hold
 * that lookup to loopback.
 */
export function readEndpoint(text: unknown): Endpoint {
  if (typeof text !== 'string' || text.length > 2048 || !/^[!-~]+$/.test(text) || /[\\@?#]/.test(text)) throw refusal('endpoint-refused', 'not-started')
  const scheme = text.startsWith('https://') ? 'https:' : text.startsWith('http://') ? 'http:' : ''
  if (scheme === '') throw refusal('endpoint-refused', 'not-started')
  const rest = text.slice(scheme.length + 2)
  const authority = rest.split('/', 1)[0]!
  const host = authority.startsWith('[') ? authority.slice(0, authority.indexOf(']') + 1) : authority.split(':', 1)[0]!
  const port = authority.slice(host.length)
  if (host === '' || port !== '' && !/^:[0-9]{1,5}$/.test(port)) throw refusal('endpoint-refused', 'not-started')
  let url: URL
  try { url = new URL(text) } catch { throw refusal('endpoint-refused', 'not-started') }
  if (url.protocol !== scheme || url.username !== '' || url.password !== '' || url.search !== '' || url.hash !== '') throw refusal('endpoint-refused', 'not-started')
  if (scheme === 'http:' && (!loopbackLiteral(host) || url.hostname !== host)) throw refusal('endpoint-refused', 'not-started')
  return { text, href: url.href }
}
