/**
 * `leaveOutTools` carrying the history readers by name (agent#449). leaveOutTools is a run option outside the
 * contract's schemas, so, as for the history family (agent#430), the two engines' tests carry the shared cases:
 * go/context/leave_out_readers_test.go holds the same ones in the same order.
 */
import { describe, expect, it } from 'vitest'
import vector from '../../../contract/vectors/chat/chat-retain.json'
import { ChatContext, INDEX_NOTICE, indexNotice } from './chat'
import { contextualSession } from './session'
import { HISTORY_READERS, readLeaveOutTools, leftOutRefusal } from '../engines/contract'
import { normalize } from '../thinking'
import type { AssistantSession, HostTool } from '../engine'

const open = (chat: ChatContext, leaveOutTools: string[] | undefined) => contextualSession({
  prompt: 'Look.', testPrompt: '', tools: [], callTool: async () => { throw Error('unused') },
  hostTools: vector.fixture.tools.map(declared => ({
    name: declared.name, description: declared.name, inputSchema: { type: 'object' }, effect: 'read', taxonomy: { operation: 'read', effect: 'read' },
    contextPolicy: declared.contextPolicy, execute: async () => ({ content: [{ type: 'text', text: 'Note n-1: the renewal is due in March.' }] })
  }) as HostTool),
  model: { family: 'openai-compatible', model: 'fixture', call: async () => { throw Error('unused') } },
  thinking: normalize('off', 'openai-compatible'), signal: new AbortController().signal, allowConversation: true, interactive: true, critic: 'off',
  context: { currentRequest: { message: 'Look.', input: 'Look.' }, chat }, leaveOutTools
} as unknown as AssistantSession)

type Ready = Awaited<ReturnType<typeof open>>
const unmarked = (text: string) => text.replace(/\b[0-9a-f]{32}\b/g, 'MARKER')
const olderResultsOf = (text: string) => (JSON.parse(text.split('\n').find(line => line.startsWith('{"steps"'))!) as { olderResults: string }).olderResults
const indexOf = (ready: Ready) => (ready.context as unknown as { indexWithin(allowance: number, room: number): string }).indexWithin(100000, 100000)

/** A second run of a chat that holds one kept result, leaving out `leave`. */
async function secondRun(leave?: string[]) {
  const chat = new ChatContext({ scope: vector.fixture.scope })
  const first = await open(chat, undefined)
  await (first.session.values.hostTools as HostTool[]).find(tool => tool.name === 'get_notes')!.execute({}, new AbortController().signal)
  first.context.close()
  return open(chat, leave)
}

describe('a history reader named in leaveOutTools (agent#449)', () => {
  it('is left out of the author\'s offer alone, and a call to it is refused with the left-out reason', async () => {
    for (const reader of HISTORY_READERS) {
      const ready = await open(new ChatContext({ scope: vector.fixture.scope }), [reader])
      for (const name of HISTORY_READERS) expect(ready.context.historyLeftOut(name), `${reader} left out: ${name}`).toBe(name === reader)
      expect(ready.context.historyLeftOut('get_notes')).toBe(false)
      expect(leftOutRefusal(reader)).toBe(`${reader} is left out of this run by its host.`)
      ready.context.close()
    }
  })

  it('is the family when named with it', async () => {
    const family = await open(new ChatContext({ scope: vector.fixture.scope }), ['history'])
    const both = await open(new ChatContext({ scope: vector.fixture.scope }), ['read_window', 'history', 'read_window'])
    for (const name of HISTORY_READERS) {
      expect(both.context.historyLeftOut(name)).toBe(true)
      expect(both.context.historyLeftOut(name)).toBe(family.context.historyLeftOut(name))
      expect(both.context.indexNamesReader(name)).toBe(true)
      expect(both.context.indexNamesReader(name)).toBe(family.context.indexNamesReader(name))
    }
    family.context.close(); both.context.close()
  })

  it('is refused when it is no reader, and the four readers are admitted', async () => {
    for (const names of [['read_windows'], ['Search'], ['read_window', 'list_contexts'], ['read context'], ['read_window', '']]) {
      await expect(open(new ChatContext({ scope: vector.fixture.scope }), names)).rejects.toThrow(/leaveOutTools names a tool family that is none of/)
    }
    expect([...readLeaveOutTools(['plan', ...HISTORY_READERS])]).toEqual(['plan', ...HISTORY_READERS])
  })

  it('leaves the index text as it is with nothing left out by name, and names only the readers the author is offered otherwise', async () => {
    expect(indexNotice(true, true, true)).toBe(INDEX_NOTICE)
    const today = unmarked(indexOf(await secondRun()))
    expect(today.startsWith(INDEX_NOTICE)).toBe(true)
    expect(olderResultsOf(today)).toBe('list_context lists every entry this chat retains, the ones omitted here among them.')
    for (const leave of [['history'], ['history', 'read_window'], ['read_context'], ['edits']]) expect(unmarked(indexOf(await secondRun(leave))), leave.join()).toBe(today)
    for (const [leave, read, search, list] of [[['read_window'], false, true, true], [['search'], true, false, true], [['list_context'], true, true, false], [['read_window', 'search', 'list_context'], false, false, false]] as const) {
      const got = unmarked(indexOf(await secondRun([...leave])))
      expect(got.startsWith(indexNotice(read, search, list)), leave.join()).toBe(true)
      expect(got).not.toBe(today)
      expect(got.includes('Read one with read_window')).toBe(read)
      expect(got.includes('search finds text')).toBe(search)
      expect(got.includes('list_context lists every entry')).toBe(list)
      if (!read) expect(got).toContain('read_window is left out of this run')
      expect(olderResultsOf(got)).toBe(list ? 'list_context lists every entry this chat retains, the ones omitted here among them.' : 'list_context is left out of this run, so the entries omitted here are not listed.')
    }
  })
})
