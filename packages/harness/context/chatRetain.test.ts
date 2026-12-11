/**
 * `contextPolicy.chatRetain` (agent#448): a host tool whose results a chat's ledger does not keep.
 * contract/vectors/chat/chat-retain.json states the cases; Go reads the same ones (go/context/chat_retain_test.go).
 */
import { describe, expect, it } from 'vitest'
import vector from '../../../contract/vectors/chat/chat-retain.json'
import { ChatContext, INDEX_NOTICE, INDEX_SOURCE } from './chat'
import { PRIVATE_ID_PREFIX } from './ledger'
import { CONTEXT_DEFAULTS } from './policy'
import { contextualSession } from './session'
import { runtimeToolContextPolicy, keptInChat } from './toolPolicy'
import { OPENING, unframeData } from '../framing'
import { normalize } from '../thinking'
import type { AssistantSession, HostTool } from '../engine'

const MARKER = 'a'.repeat(32)
const UNAVAILABLE = 'This context reference is unavailable in the current execution. Read the current object or history again.'
const calls = vector.fixture.calls as { tool: string; arguments: Record<string, unknown>; text: string }[]

/** The vector's tools, each a read declared by the vector's contextPolicy, counting its runs. */
function tools(ran: Record<string, number>): HostTool[] {
  return vector.fixture.tools.map(declared => ({
    name: declared.name, description: declared.name, inputSchema: { type: 'object' }, effect: 'read', taxonomy: { operation: 'read', effect: 'read' },
    contextPolicy: declared.contextPolicy,
    execute: async () => { ran[declared.name] = (ran[declared.name] ?? 0) + 1; return { content: [{ type: 'text', text: calls.find(call => call.tool === declared.name)!.text }] } }
  }) as HostTool)
}

const open = (chat: ChatContext, ran: Record<string, number>) => contextualSession({
  prompt: 'Look.', testPrompt: '', tools: [], hostTools: tools(ran), callTool: async () => { throw Error('unused') },
  model: { family: 'openai-compatible', model: 'fixture', call: async () => { throw Error('unused') } },
  thinking: normalize('off', 'openai-compatible'), signal: new AbortController().signal, allowConversation: true, interactive: true, critic: 'off',
  context: { currentRequest: { message: 'Look.', input: 'Look.' }, chat }
} as AssistantSession)

type Ready = Awaited<ReturnType<typeof open>>
const run = (ready: Ready, name: string, args: Record<string, unknown>) =>
  (ready.session.values.hostTools as HostTool[]).find(tool => tool.name === name)!.execute(args, new AbortController().signal)
const listed = (ready: Ready) => {
  const ids: Record<string, string> = {}
  const labels: string[] = []
  for (const row of (ready.context.ledger.list() as { items: { label: string; contextId: string }[] }).items) if (row.label.startsWith('get_')) { labels.push(row.label); ids[row.label] = row.contextId }
  return { labels, ids }
}
const indexTools = (ready: Ready) => {
  const text = ready.context.ledger.chat!.index(CONTEXT_DEFAULTS, MARKER)
  expect(text.startsWith(INDEX_NOTICE)).toBe(true)
  const marker = text.match(new RegExp(`^${OPENING} ([0-9a-f]{32}) from ${INDEX_SOURCE};`, 'm'))![1]!
  return (JSON.parse(unframeData(text.slice(INDEX_NOTICE.length), marker)!) as { steps: { tool: string }[] }).steps.map(step => step.tool)
}
const refusedRead = (ready: Ready, id: string) => {
  expect(() => ready.context.ledger.read({ id })).toThrow(UNAVAILABLE)
  expect(() => ready.context.ledger.readUnits({ id })).toThrow(UNAVAILABLE)
}

describe('contextPolicy.chatRetain', () => {
  it('keeps a tool\'s results out of the chat and in its own run, as the vector says', async () => {
    const chat = new ChatContext({ scope: vector.fixture.scope }), ran: Record<string, number> = {}
    const first = await open(chat, ran)
    for (const call of calls) await run(first, call.tool, call.arguments)
    const { labels, ids } = listed(first)
    expect(labels).toEqual(vector.expect.firstRun.entryLabels)
    for (const label of vector.expect.firstRun.readable) expect(JSON.stringify(first.context.ledger.read({ id: ids[label]! }))).toContain(calls.find(call => call.tool === label)!.text)
    expect(first.context.ledger.search({ pattern: 'second tier' }).matches.length).toBeGreaterThan(0)
    expect([...chat.entries.keys()].some(id => id.includes('get_account'))).toBe(false)
    first.context.close()

    const second = await open(chat, ran)
    expect(indexTools(second)).toEqual(vector.expect.secondRun.indexTools)
    expect(listed(second).labels).toEqual(vector.expect.secondRun.entryLabels)
    for (const label of vector.expect.secondRun.refused) refusedRead(second, ids[label]!)
    expect(second.context.ledger.search({ pattern: 'second tier' }).matches).toEqual([])
    const before = { ...ran }
    for (const call of calls) await run(second, call.tool, call.arguments)
    for (const [name, count] of Object.entries(vector.expect.secondRun.executions)) expect((ran[name] ?? 0) - (before[name] ?? 0), name).toBe(count)
    second.context.close()
  })

  it('keeps an over-limit result readable by its own run only', async () => {
    const chat = new ChatContext({ scope: vector.fixture.scope }), ran: Record<string, number> = {}
    const first = await open(chat, ran)
    const big = { content: [{ type: 'text', text: 'x'.repeat(first.context.policy.toolResultBytes + 1) }] }
    const ids: Record<string, string> = {}
    for (const name of [...vector.expect.firstRun.overLimitReadable, ...vector.expect.secondRun.overLimitRefused]) {
      const shown = await first.context.result(name, big) as { structuredContent: { contextId: string } }
      ids[name] = shown.structuredContent.contextId
      expect(ids[name], name).toBeTruthy()
      expect(() => first.context.ledger.read({ id: ids[name]! })).not.toThrow()
    }
    first.context.close()
    const second = await open(chat, ran)
    for (const name of vector.expect.secondRun.overLimitReadable) expect(() => second.context.ledger.read({ id: ids[name]! }), name).not.toThrow()
    for (const name of vector.expect.secondRun.overLimitRefused) refusedRead(second, ids[name]!)
    second.context.close()
  })

  it('keeps a runtime tool in the chat whatever policy the wrapper is handed', async () => {
    for (const name of ['get_schema', 'get_dialect_contract', 'get_dialect_schema', 'get_dialect_reference', 'get_artifact_version_options', 'evaluate', 'anything_else', '']) expect(runtimeToolContextPolicy(name).chatRetain, name).toBeUndefined()
    const chat = new ChatContext({ scope: 'chat-retain-runtime' })
    const ready = await open(chat, {})
    await ready.context.execution.wrapRead('get_schema', async () => ({ content: [{ type: 'text', text: 'schema' }] }), { immutable: true, chatRetain: false }, true, { runtime: true })({})
    expect(chat.entries.size).toBe(1)
    ready.context.close()
  })

  it('reads an absent member and true as kept, and false as not', () => {
    expect([undefined, {}, { chatRetain: true }, { immutable: true }].map(keptInChat)).toEqual([true, true, true, true])
    expect(keptInChat({ chatRetain: false })).toBe(false)
  })

  it('carries a private entry in the run\'s checkpoint and holds it private on a resume into the same chat', async () => {
    const chat = new ChatContext({ scope: vector.fixture.scope }), ran: Record<string, number> = {}
    const first = await open(chat, ran)
    await run(first, 'get_account', { id: 'a-7' })
    const saved = first.context.ledger.snapshot()
    expect(saved.entries).toHaveLength(1)
    expect(saved.entries[0]!.id).toContain(':' + PRIVATE_ID_PREFIX + 'result-get_account-')
    first.context.close()
    const resumed = await open(chat, ran)
    await resumed.context.ledger.restore(saved)
    expect(() => resumed.context.ledger.read({ id: saved.entries[0]!.id })).not.toThrow()
    expect(chat.entries.size).toBe(0)
    resumed.context.close()
    const later = await open(chat, ran)
    refusedRead(later, saved.entries[0]!.id)
    later.context.close()
  })
})
