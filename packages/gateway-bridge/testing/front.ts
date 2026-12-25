// A scripted front on a loopback port, holding the profile of the gateway's MCP front
// (go/mcp_http.go and go/mcp.go of the gateway): initialize sets Mcp-Session-Id, the notification is
// answered 202, an unknown session 404 with code transport_session_unknown, DELETE ends a session, and
// every answer is application/json. Each method's answer can be replaced by a test.
import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http'
import type { AddressInfo } from 'node:net'
import { AUTHORITY, callResult, envelope, listed, type Fixture } from './fixtures.js'

export interface Seen {
  readonly method: string
  readonly path: string
  readonly headers: IncomingMessage['headers']
  /** Header names as sent, in order, with their values. */
  readonly raw: readonly string[]
  readonly body: string
  readonly json: Record<string, any> | undefined
}

export type Handler = (seen: Seen, response: ServerResponse, front: Front) => void | Promise<void>
type Kind = 'initialize' | 'initialized' | 'list' | 'call' | 'end'

export function answer(response: ServerResponse, status: number, body: unknown, headers: Record<string, string> = {}): void {
  const text = typeof body === 'string' ? body : JSON.stringify(body)
  response.writeHead(status, { 'content-type': 'application/json', ...headers })
  response.end(text)
}

export const rpc = (seen: Seen, result: unknown) => ({ jsonrpc: '2.0', id: seen.json?.id, result })

export class Front {
  readonly seen: Seen[] = []
  readonly sessions = new Set<string>()
  readonly handlers: Partial<Record<Kind, Handler>> = {}
  /** Each envelope the front signed, in order. */
  readonly envelopes: Record<string, any>[] = []
  url = ''
  private minted = 0
  private server: Server | undefined

  constructor(readonly fixture: Fixture, readonly tools: string[] = ['query']) {}

  static async start(fixture: Fixture, tools?: string[], host = '127.0.0.1'): Promise<Front> {
    const front = new Front(fixture, tools)
    // The gateway's Go server reads headers to 1 MB; the platform's default of 16 KiB would refuse a chain at its bound.
    const server = createServer({ maxHeaderSize: 1 << 20 }, (request, response) => { void front.serve(request, response) })
    front.server = server
    await new Promise<void>(resolve => server.listen(0, host, resolve))
    const { port } = server.address() as AddressInfo
    front.url = `http://${host.includes(':') ? `[${host}]` : host}:${port}/mcp`
    return front
  }

  on(kind: Kind, handler: Handler): this { this.handlers[kind] = handler; return this }

  /** Every request by its JSON-RPC method, or DELETE. */
  methods(): string[] { return this.seen.map(s => s.method === 'DELETE' ? 'DELETE' : String(s.json?.method)) }

  expire(): void { this.sessions.clear() }

  close(): Promise<void> {
    return new Promise(resolve => { this.server?.closeAllConnections(); this.server?.close(() => resolve()) })
  }

  private async serve(request: IncomingMessage, response: ServerResponse): Promise<void> {
    const chunks: Buffer[] = []
    for await (const chunk of request) chunks.push(chunk as Buffer)
    const body = Buffer.concat(chunks).toString('utf8')
    let json: Record<string, any> | undefined
    try { json = body === '' ? undefined : JSON.parse(body) } catch { json = undefined }
    const seen: Seen = { method: request.method ?? '', path: request.url ?? '', headers: request.headers, raw: request.rawHeaders, body, json }
    this.seen.push(seen)
    const kind: Kind = seen.method === 'DELETE' ? 'end' : json?.method === 'initialize' ? 'initialize' : json?.method === 'notifications/initialized' ? 'initialized' : json?.method === 'tools/list' ? 'list' : 'call'
    const handler = this.handlers[kind]
    if (handler !== undefined) { await handler(seen, response, this); return }
    this.profile(kind, seen, response)
  }

  /** What the front's design answers. */
  profile(kind: Kind, seen: Seen, response: ServerResponse): void {
    if (kind !== 'initialize') {
      const session = seen.headers['mcp-session-id']
      if (typeof session !== 'string') { answer(response, 400, { error: 'Mcp-Session-Id is required', code: 'transport_session_required' }); return }
      if (!this.sessions.has(session)) { answer(response, 404, { error: 'no such session', code: 'transport_session_unknown' }); return }
    }
    switch (kind) {
      case 'initialize': {
        const session = `session-${String(++this.minted).padStart(4, '0')}`
        this.sessions.add(session)
        answer(response, 200, rpc(seen, { protocolVersion: '2025-06-18', capabilities: { tools: {} }, serverInfo: { name: AUTHORITY, version: '0.58.0' }, instructions: 'fixture' }), { 'mcp-session-id': session })
        return
      }
      case 'initialized':
        response.writeHead(202).end()
        return
      case 'list':
        answer(response, 200, rpc(seen, { tools: [...this.tools.map(tool => listed(this.fixture, tool)), { name: 'engine.seal', inputSchema: { type: 'object' } }] }))
        return
      case 'end':
        this.sessions.delete(seen.headers['mcp-session-id'] as string)
        answer(response, 200, { ended: seen.headers['mcp-session-id'] })
        return
      case 'call': {
        const params = seen.json?.params
        const tool = String(params?.name).split('.').slice(1).join('.')
        const session = params?._meta?.['io.judgment-pack/session']
        const signed = envelope(this.fixture, tool, params?.arguments, session)
        this.envelopes.push(signed)
        answer(response, 200, rpc(seen, callResult(signed)))
      }
    }
  }
}
