/**
 * The entry a compaction retains where its span holds an unkept result (agent#448). The cases are
 * contract/vectors/chat/chat-retain-compaction.json; Go reads the same ones (go/context/chat_retain_compaction_test.go).
 */
import { describe, expect, it } from 'vitest'
import type { ModelMessage } from 'ai'
import vector from '../../../contract/vectors/chat/chat-retain-compaction.json'
import { ChatContext } from './chat'
import { PRIVATE_ID_PREFIX } from './ledger'
import { contextualSession } from './session'
import { normalize } from '../thinking'
import type { AssistantSession, HostTool } from '../engine'

const UNAVAILABLE = 'This context reference is unavailable in the current execution. Read the current object or history again.'
const { fixture } = vector

const tools = (declared: string[]): HostTool[] => fixture.tools.filter(tool => declared.includes(tool.name)).map(tool => ({
  name: tool.name, description: tool.name, inputSchema: { type: 'object' }, effect: 'read', taxonomy: { operation: 'read', effect: 'read' },
  contextPolicy: tool.contextPolicy, execute: async () => { throw Error('unused') }
}) as HostTool)

const open = (chat: ChatContext, declared: string[]) => contextualSession({
  prompt: 'Look.', testPrompt: '', tools: [], hostTools: tools(declared), callTool: async () => { throw Error('unused') },
  model: { family: 'openai-compatible', model: 'scripted-model', call: async () => new Response() },
  thinking: normalize('off', 'openai-compatible'), signal: new AbortController().signal,
  context: { currentRequest: { message: 'Look.', input: 'Look.' }, chat, configuration: { version: 1, models: { 'scripted-model': { contextWindowTokens: fixture.window, outputTokens: 1024 } } } }
} as AssistantSession)
type Ready = Awaited<ReturnType<typeof open>>

/** A run of the chat that compacts a transcript whose first exchange is a call of `tool` and its result. */
async function compacting(chat: ChatContext, declared: string[], tool: string): Promise<Ready> {
  const ready = await open(chat, declared)
  const history: ModelMessage[] = [
    { role: 'user', content: fixture.task },
    { role: 'assistant', content: [{ type: 'tool-call', toolCallId: fixture.exchange.callId, toolName: tool, input: fixture.exchange.arguments }] },
    { role: 'tool', content: [{ type: 'tool-result', toolCallId: fixture.exchange.callId, toolName: tool, output: { type: 'text', value: fixture.text } }] }
  ]
  for (let at = 0; at < fixture.discussion.rounds; at++) history.push({ role: 'assistant', content: fixture.discussion.text.repeat(fixture.discussion.repeat) }, { role: 'user', content: 'continue' })
  await ready.context.messages(history, 'host', [])
  expect(ready.context.usage([]).compactions).toBe(1)
  return ready
}
const stepsId = (ready: Ready) => (ready.context.ledger.list() as { items: { label: string; contextId: string }[] }).items.find(row => row.label === fixture.entryLabel)?.contextId
const finds = (ready: Ready) => ready.context.ledger.search({ pattern: fixture.searchPattern }).matches.length > 0
const chatHoldsSteps = (chat: ChatContext) => [...chat.entries.keys()].some(id => id.includes('completed-steps'))

describe('the entry a compaction retains', () => {
  it('keeps an unkept result\'s text out of the chat\'s ledger, and in its own run', async () => {
    const expected = vector.expect.unkeptSpan, chat = new ChatContext({ scope: fixture.scope })
    const first = await compacting(chat, ['get_notes', 'get_account'], expected.tool)
    const id = stepsId(first)
    expect(id !== undefined).toBe(expected.firstRun.listsEntry)
    expect(finds(first)).toBe(expected.firstRun.searchFinds)
    expect(JSON.stringify(first.context.ledger.read({ id: id! }))).toContain(fixture.searchPattern)
    expect(chatHoldsSteps(chat)).toBe(expected.chatLedgerHoldsEntry)
    first.context.close()

    const second = await open(chat, [])
    expect(stepsId(second) !== undefined).toBe(expected.secondRun.listsEntry)
    expect(finds(second)).toBe(expected.secondRun.searchFinds)
    expect(() => second.context.ledger.read({ id: id! })).toThrow(UNAVAILABLE)
    expect(() => second.context.ledger.readUnits({ id: id! })).toThrow(UNAVAILABLE)
    second.context.close()
  })

  it('retains the chat\'s entry as before where the span holds no unkept result', async () => {
    const expected = vector.expect.keptSpan, chat = new ChatContext({ scope: fixture.scope })
    const first = await compacting(chat, ['get_notes', 'get_account'], expected.tool)
    const id = stepsId(first)!
    first.context.close()
    expect(chatHoldsSteps(chat)).toBe(expected.chatLedgerHoldsEntry)
    const second = await open(chat, [])
    expect(stepsId(second) !== undefined).toBe(expected.secondRun.listsEntry)
    expect(finds(second)).toBe(expected.secondRun.searchFinds)
    second.context.close()
    // The id carries the digest of the entry's text: the same id is the same bytes, the other tool declared or not.
    const alone = await compacting(new ChatContext({ scope: fixture.scope }), ['get_notes'], expected.tool)
    expect(stepsId(alone) === id).toBe(expected.sameEntryIdWithoutTheOtherTool)
    expect(id).not.toContain(PRIVATE_ID_PREFIX)
    alone.context.close()
  })
})

describe('the operation entries the run retains', () => {
  it('retains a completed operation of an unkept tool for its run only', async () => {
    const expected = vector.expect.operations
    for (const tool of [expected.unkeptTool, expected.keptTool] as ('get_account' | 'get_notes')[]) {
      const chat = new ChatContext({ scope: fixture.scope }), first = await open(chat, ['get_notes', 'get_account'])
      first.context.execution.observe({ type: 'tool_call', callId: fixture.exchange.callId, name: tool, args: fixture.exchange.arguments } as never)
      first.context.execution.observe({ type: 'tool_result', callId: fixture.exchange.callId, name: tool, isError: false, text: fixture.text } as never)
      await first.context.execution.retainProgress(false)
      expect(finds(first), tool).toBe(expected.firstRunSearchFinds)
      expect([...chat.entries.keys()].some(id => id.includes(':operation-')), tool).toBe(expected.chatLedgerHoldsOperationOf[tool])
      first.context.close()
      const second = await open(chat, [])
      expect(finds(second), tool).toBe(expected.secondRunSearchFinds[tool])
      second.context.close()
    }
  })
})
