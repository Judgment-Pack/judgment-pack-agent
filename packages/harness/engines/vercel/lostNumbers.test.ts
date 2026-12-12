/**
 * A number past a double, in a Gemini call through the `vercel` engine (#286). The AI SDK's Gemini provider
 * writes a call's arguments out with `JSON.stringify` before the harness reads them, so `{"q":1e400}` was
 * run as `{"q":null}`. The relay now reads each Gemini answer for such numbers, and the call is refused
 * with the refusal a host write the record cannot hold gets (`DurableRequestUnrecordable`): the tool is
 * never run with a `null` the model did not write. Every row's text is written by hand.
 */
import { createGoogleGenerativeAI } from '@ai-sdk/google'
import { wrapLanguageModel } from 'ai'
import { describe, expect, it } from 'vitest'
import { MemoryRunStore } from '../../storage/run'
import { DURABLE_REQUEST_UNRECORDABLE } from '../../failures'
import { toolListDigest } from '../../toolSources'
import { ofType, sseTurn, streamed, vercelTurn, type EndpointRequest } from '../../testing/scripted'
import type { HostTool, ModelCall } from '../../engine'
import { vercel } from '.'
import { callsIn, holdsInfinity, lostNumberMiddleware, lostNumbers } from './lostNumbers'
import { PLACEHOLDER_ORIGIN, placeholderBase, relayFetch } from './relay'

const REFUSED = 'DurableRequestUnrecordable'

/** One Gemini part that calls `change_record` with exactly the argument text given. */
const call = (args: string, name = 'change_record') => `{"functionCall":{"name":"${name}","args":${args}}}`

/** One streamed event holding these parts. */
const event = (...parts: string[]) => `data: {"candidates":[{"content":{"role":"model","parts":[${parts.join(',')}]},"index":0}]}\n\n`
const finish = 'data: {"candidates":[{"content":{"role":"model","parts":[]},"index":0,"finishReason":"STOP"}]}\n\n'
const done = event('{"text":"Done."}') + finish

/** The answer that is whole JSON where a stream was asked for. */
const whole = (...parts: string[]) => `{"candidates":[{"content":{"role":"model","parts":[${parts.join(',')}]},"index":0,"finishReason":"STOP"}]}`

/** A body that arrives in pieces of `size` bytes, so a number, a line and an event are cut anywhere. */
const piecesOf = (text: string, size: number, type = 'text/event-stream') => {
  const bytes = new TextEncoder().encode(text)
  let at = 0
  return new Response(new ReadableStream<Uint8Array>({
    pull(controller) {
      if (at >= bytes.length) return controller.close()
      controller.enqueue(bytes.slice(at, at + size))
      at += size
    }
  }), { status: 200, headers: { 'content-type': type } })
}

type Answer = (request: number) => Response

/** The answers a refusal wrote, and the ones a tool did: a refusal is answered before a tool that is run, so the order is not the calls'. */
const refusals = (answers: string[]) => answers.filter((text) => text.includes(REFUSED))
const ranAnswers = (answers: string[]) => answers.filter((text) => text.startsWith('ran '))

/** One turn on a Gemini endpoint whose first answer is `first`, with a reading tool, a writing tool or one held for approval. */
async function geminiTurn(first: Answer, kind: 'read' | 'write' | 'ask' = 'read') {
  const executed: unknown[] = []
  const declared = { name: 'change_record', description: 'Change one record', inputSchema: { type: 'object' }, taxonomy: kind === 'ask' ? { operation: 'act', effect: 'act' } as const : kind === 'read' ? { operation: 'read', effect: 'read' } as const : { operation: 'own-state', effect: 'pure' } as const }
  const base = { ...declared, ...(kind === 'read' ? { effect: 'read' as const } : kind === 'write' ? { effect: 'workflow' as const } : {}) }
  const tool = (kind === 'ask'
    ? { ...base, effectClass: 'act', approve: () => 'ask', source: { kind: 'custom', id: 'tracker', trust: 'person', version: '1', toolListDigest: await toolListDigest([declared] as never), identity: { kind: 'connection', label: 'tracker' } } }
    : base) as unknown as HostTool
  const withName = { ...tool, execute: async (args: unknown) => { executed.push(args); return { content: [{ type: 'text' as const, text: `ran ${executed.length}` }] } } } as HostTool
  let requests = 0
  const record = await vercelTurn({
    engine: vercel,
    hostTools: [withName],
    answer: () => streamed(sseTurn({ text: 'not this endpoint' })),
    session: {
      model: { family: 'gemini', model: 'fixture', call: async () => first(++requests) } as never,
      context: { currentRequest: { message: 'Change it.', input: 'Change it.' }, ...(kind === 'read' ? {} : { runStore: { store: new MemoryRunStore(), id: 'gemini-lost' } }) }
    }
  })
  const results = ofType(record.events, 'tool_result')
  return { executed, results, answers: results.map((item) => item.text), asked: ofType(record.events, 'approval_requested'), errors: ofType(record.events, 'error'), calls: ofType(record.events, 'tool_call') }
}

const sse = (text: string, size?: number): Response => size === undefined ? new Response(text, { status: 200, headers: { 'content-type': 'text/event-stream' } }) : piecesOf(text, size)

describe('a number past a double in a Gemini call, through vercel (#286)', () => {
  // Each of these reads as an infinity, at any depth, and either sign. The tool is not run.
  it.each([
    ['a number past a double', '{"q":1e400}'],
    ['the other sign', '{"q":-1e400}'],
    ['nested in an object', '{"a":{"b":1e999}}'],
    ['nested in an array', '{"a":[1,[2,{"c":-2.5e500}]]}'],
    ['written with a fraction and a plus sign', '{"q":1.5E+400}']
  ])('refuses it and never runs the tool with null: %s', async (_label, args) => {
    const out = await geminiTurn((n) => sse(n === 1 ? event(call(args)) + finish : done))
    expect(out.executed).toEqual([])
    expect(out.answers).toHaveLength(1)
    expect(out.answers[0]).toContain(REFUSED)
    expect(out.results[0]!.isError).toBe(true)
    expect(out.errors).toEqual([])
  })

  // What is held exactly, or is not a number, runs as it always did.
  it.each([
    ['a number at the edge of a double', '{"q":1e308}', { q: 1e308 }],
    ['the same, negative', '{"q":-1e308}', { q: -1e308 }],
    ['a number in a string value', '{"q":"1e400"}', { q: '1e400' }],
    ['a number in a name', '{"1e400":1}', { '1e400': 1 }],
    ['a null the model wrote', '{"q":null}', { q: null }],
    ['a number below a double', '{"q":1e-400}', { q: 0 }],
    ['no arguments at all', '{}', {}]
  ])('runs what holds no such number: %s', async (_label, args, ran) => {
    const out = await geminiTurn((n) => sse(n === 1 ? event(call(args)) + finish : done))
    expect(out.executed).toEqual([ran])
    expect(out.answers).toEqual(['ran 1'])
  })

  // The ordinal: two calls in one answer, and only the one that holds the number is refused.
  it.each([
    ['in one event', () => event(call('{"q":1}'), call('{"q":1e400}')) + finish],
    ['in two events', () => event(call('{"q":1}')) + event(call('{"q":1e400}')) + finish],
    ['cut anywhere', () => event(call('{"q":1}'), call('{"q":1e400}')) + finish]
  ])('refuses only the second of two calls, %s', async (label, text) => {
    const out = await geminiTurn((n) => n === 1 ? sse(text(), label === 'cut anywhere' ? 5 : undefined) : sse(done))
    // What the tool was given is the first call alone: the second is the one that was refused.
    expect(out.executed).toEqual([{ q: 1 }])
    expect(ranAnswers(out.answers)).toEqual(['ran 1'])
    expect(refusals(out.answers)).toHaveLength(1)
  })

  it('refuses only the first of two, and only the middle of three', async () => {
    const first = await geminiTurn((n) => sse(n === 1 ? event(call('{"q":1e400}'), call('{"q":2}')) + finish : done))
    expect(first.executed).toEqual([{ q: 2 }])
    expect(refusals(first.answers)).toHaveLength(1)
    expect(ranAnswers(first.answers)).toEqual(['ran 1'])
    const middle = await geminiTurn((n) => sse(n === 1 ? event(call('{"q":1}'), call('{"q":-1e400}'), call('{"q":3}')) + finish : done))
    expect(middle.executed).toEqual([{ q: 1 }, { q: 3 }])
    expect(refusals(middle.answers)).toHaveLength(1)
    expect(ranAnswers(middle.answers)).toEqual(['ran 1', 'ran 2'])
  })

  it('keeps the count when text and a call with no arguments come between', async () => {
    const out = await geminiTurn((n) => sse(n === 1
      ? event('{"text":"Working."}') + event('{"functionCall":{"name":"change_record"}}') + event('{"text":"More."}', call('{"q":1e400}')) + event(call('{"q":4}')) + finish
      : done))
    expect(out.executed).toEqual([{}, { q: 4 }])
    expect(refusals(out.answers)).toHaveLength(1)
    expect(ranAnswers(out.answers)).toEqual(['ran 1', 'ran 2'])
  })

  it('reads an answer that is whole JSON where a stream was asked for', async () => {
    const out = await geminiTurn((n) => n === 1
      ? new Response(whole(call('{"q":1}'), call('{"q":1e400}')), { status: 200, headers: { 'content-type': 'application/json' } })
      : sse(done))
    expect(out.executed).toEqual([{ q: 1 }])
    expect(ranAnswers(out.answers)).toEqual(['ran 1'])
    expect(refusals(out.answers)).toHaveLength(1)
  })

  it('refuses the same call, and the same words, with a run store, before a row is claimed', async () => {
    const out = await geminiTurn((n) => sse(n === 1 ? event(call('{"q":1e400}'), call('{"q":1}')) + finish : done), 'write')
    expect(out.executed).toEqual([{ q: 1 }])
    // The refusal the writer gives a write it cannot record, word for word.
    expect(refusals(out.answers)).toEqual([DURABLE_REQUEST_UNRECORDABLE])
    expect(ranAnswers(out.answers)).toEqual(['ran 1'])
  })

  it('asks nobody about a call held for approval', async () => {
    // The tool has a source, so the model names it by the source's prefix.
    const held = await geminiTurn((n) => sse(n === 1 ? event(call('{"q":1}', 'tracker__change_record')) + finish : done), 'ask')
    expect(held.asked).toHaveLength(1)
    const out = await geminiTurn((n) => sse(n === 1 ? event(call('{"q":1e400}', 'tracker__change_record')) + finish : done), 'ask')
    expect(out.asked).toEqual([])
    expect(out.executed).toEqual([])
    expect(out.answers[0]).toContain(REFUSED)
  })

  it('reports the call and its refusal on the stream, with one id', async () => {
    const out = await geminiTurn((n) => sse(n === 1 ? event(call('{"q":1e400}')) + finish : done))
    expect(out.calls).toHaveLength(1)
    expect(out.results[0]).toMatchObject({ name: 'change_record', isError: true })
    expect((out.calls[0] as { callId?: string }).callId).toBe((out.results[0] as { callId?: string }).callId)
  })
})

describe('the other families are read as they always were (#286)', () => {
  // A request on another wire leaves the relay untouched: the answer handed back is the one the endpoint gave,
  // and nothing is asked of the reader.
  it.each([['anthropic', '/v1/messages'], ['openai-compatible', '/chat/completions']] as const)('%s: the answer passes as it came, and nothing is read', async (family, path) => {
    const answers = [new Response('data: {"a":1e400}\n\n', { headers: { 'content-type': 'text/event-stream' } }), new Response('{"a":1e400}', { headers: { 'content-type': 'application/json' } })]
    for (const answer of answers) {
      const touched: string[] = []
      const marks = { ...lostNumbers(), begin: () => touched.push('begin'), frame: () => touched.push('frame'), answer: () => touched.push('answer'), called: () => touched.push('called') }
      const fetch = relayFetch({ family, call: async () => answer, signal: new AbortController().signal, marks })
      const body = JSON.stringify({ stream: answer.headers.get('content-type') === 'text/event-stream' })
      const got = await fetch(`${PLACEHOLDER_ORIGIN}${path}`, { body })
      expect(touched).toEqual([])
      if (answer.headers.get('content-type') === 'text/event-stream') expect(got).toBe(answer)
      else expect(await got.text()).toContain('"a"')
    }
  })

  // These wires hand the harness the model's text, so the number is read by the harness itself. The canonical JSON of what
  // was read would write an infinity as null, so executeHost refuses the call on every engine and kind of call (#461), with
  // the refusal the Gemini call takes and a write the record cannot hold gets: the tool is never run with a null.
  it.each([['openai-compatible'], ['anthropic']] as const)('%s, through vercel: a read of a number past a double is refused, never run as null', async (family) => {
    const executed: unknown[] = []
    const tool: HostTool = { name: 'change_record', taxonomy: { operation: 'read', effect: 'read' }, effect: 'read', description: 'Change one record', inputSchema: { type: 'object' }, execute: async (args) => { executed.push(args); return { content: [{ type: 'text', text: 'ran' }] } } }
    let requests = 0
    const anthropic = (text?: string) => {
      const sent = (kind: string, body: object) => `event: ${kind}\ndata: ${JSON.stringify({ type: kind, ...body })}\n\n`
      return sent('message_start', { message: { id: 'm', type: 'message', role: 'assistant', model: 'm', content: [], stop_reason: null, usage: { input_tokens: 1, output_tokens: 0 } } })
        + (text === undefined ? sent('content_block_start', { index: 0, content_block: { type: 'text', text: '' } }) + sent('content_block_delta', { index: 0, delta: { type: 'text_delta', text: 'Done.' } }) : sent('content_block_start', { index: 0, content_block: { type: 'tool_use', id: 'c1', name: 'change_record', input: {} } }) + sent('content_block_delta', { index: 0, delta: { type: 'input_json_delta', partial_json: text } }))
        + sent('content_block_stop', { index: 0 }) + sent('message_delta', { delta: { stop_reason: text === undefined ? 'end_turn' : 'tool_use' }, usage: { output_tokens: 1 } }) + sent('message_stop', {})
    }
    const record = await vercelTurn({
      engine: vercel,
      hostTools: [tool],
      answer: (request: EndpointRequest) => streamed(request.number === 1 ? sseTurn({ tool: { name: 'change_record', args: { placeholder: true }, id: 'c1' } }).replace(JSON.stringify(JSON.stringify({ placeholder: true })), JSON.stringify('{"q":1e400}')) : sseTurn({ text: 'Done.' })),
      session: family === 'openai-compatible' ? {} : { model: { family, model: 'fixture', call: async () => new Response(anthropic(++requests === 1 ? '{"q":1e400}' : undefined), { status: 200, headers: { 'content-type': 'text/event-stream' } }) } as never }
    })
    expect(executed).toEqual([])
    expect(ofType(record.events, 'tool_result').map((event) => event.text)[0]).toContain(REFUSED)
  })
})

describe('what the reader counts (#286)', () => {
  const frame = (...parts: object[]) => ({ candidates: [{ content: { role: 'model', parts } }] })
  it.each([
    ['a call whose number is past a double', [{ functionCall: { name: 'f', args: { q: Infinity } } }], { calls: [true], unmapped: false }],
    ['a call that holds none', [{ functionCall: { name: 'f', args: { q: 1 } } }], { calls: [false], unmapped: false }],
    ['a call with no arguments', [{ functionCall: { name: 'f' } }], { calls: [false], unmapped: false }],
    ['arguments that are a string', [{ functionCall: { name: 'f', args: '{"q":1}' } }], { calls: [false], unmapped: false }],
    ['text, then two calls', [{ text: 'a' }, { functionCall: { name: 'f', args: {} } }, { functionCall: { name: 'g', args: { q: [-Infinity] } } }], { calls: [false, true], unmapped: false }],
    ['a part with no name, which makes no call', [{ functionCall: { args: { q: Infinity } } }, { functionCall: { name: 'f', args: {} } }], { calls: [false], unmapped: false }],
    ['arguments the provider streams in pieces', [{ functionCall: { name: 'f', partialArgs: [] } }, { functionCall: { name: 'g', args: {} } }], { calls: [false], unmapped: true }],
    ['a call that will continue', [{ functionCall: { name: 'f', willContinue: true } }], { calls: [], unmapped: true }]
  ])('a streamed frame: %s', (_label, parts, expected) => {
    expect(callsIn(frame(...parts), true)).toEqual(expected)
  })

  it('reads a whole answer by every part with a name, and only the first candidate', () => {
    const answer = { candidates: [{ content: { parts: [{ functionCall: { name: 'f', willContinue: true, args: { q: Infinity } } }] } }, { content: { parts: [{ functionCall: { name: 'g', args: {} } }] } }] }
    expect(callsIn(answer, false)).toEqual({ calls: [true], unmapped: false })
  })

  it('does not read what is not a frame, and does not follow a refused prompt', () => {
    for (const nothing of [null, 'text', 3, [], {}, { candidates: [] }, { candidates: [{}] }, { candidates: [{ content: { parts: 'no' } }] }]) expect(callsIn(nothing, true)).toEqual({ calls: [], unmapped: false })
    expect(callsIn({ ...frame({ functionCall: { name: 'f', args: {} } }), promptFeedback: { blockReason: 'SAFETY' } }, true).unmapped).toBe(true)
  })

  it('finds an infinity at any depth, and no other number', () => {
    expect(holdsInfinity({ a: [{ b: -Infinity }] })).toBe(true)
    expect(holdsInfinity({ a: [{ b: 1e308 }], c: 'Infinity', d: null, e: NaN })).toBe(true)
    expect(holdsInfinity({ a: [{ b: 1e308 }], c: 'Infinity', d: null, e: 0, f: -0 })).toBe(false)
    expect(holdsInfinity(Array.from({ length: 100000 }).reduce<unknown>((inner) => [inner], Infinity))).toBe(true)
  })

  it('lets a call through only on a mark that says it holds none', () => {
    const marks = lostNumbers()
    marks.begin()
    marks.frame(JSON.stringify(frame({ functionCall: { name: 'f', args: { q: 1 } } })))
    marks.frame('not json')
    marks.called('a')
    marks.called('b')
    expect(marks.refused('a')).toBe(false)
    // A call the reader has no mark for is refused, and so is every id of a new answer's first look.
    expect(marks.refused('b')).toBe(true)
    marks.begin()
    expect(marks.refused('a')).toBe(false)
    marks.called('c')
    expect(marks.refused('c')).toBe(true)
  })
})

// The provider itself, so the order and the count the reader assumes are the SDK's own and not the test's.
describe('the Gemini provider, as pinned (#286)', () => {
  async function through(text: string, streaming: boolean) {
    const marks = lostNumbers()
    const answer: ModelCall = async () => streaming
      ? new Response(text, { status: 200, headers: { 'content-type': 'text/event-stream' } })
      : new Response(text, { status: 200, headers: { 'content-type': 'application/json' } })
    const fetch = relayFetch({ family: 'gemini', call: answer, signal: new AbortController().signal, marks })
    const model = wrapLanguageModel({
      model: createGoogleGenerativeAI({ baseURL: placeholderBase('gemini'), apiKey: 'placeholder', fetch })('fixture'),
      middleware: lostNumberMiddleware(marks)
    })
    const options = { prompt: [{ role: 'user' as const, content: [{ type: 'text' as const, text: 'go' }] }], tools: [{ type: 'function' as const, name: 'change_record', description: 'Change', inputSchema: { type: 'object' as const } }] }
    const ids: string[] = []
    if (streaming) {
      const { stream } = await model.doStream(options)
      const reader = stream.getReader()
      for (;;) {
        const { done: ended, value } = await reader.read()
        if (ended) break
        if (value.type === 'tool-call') ids.push(value.toolCallId)
      }
    } else {
      const result = await model.doGenerate(options)
      for (const part of result.content) if (part.type === 'tool-call') ids.push(part.toolCallId)
    }
    return { ids, refused: ids.map((id) => marks.refused(id)) }
  }

  // Gemini may send no id, so the provider makes one up: the mark has to reach it by position.
  it.each([
    ['streamed', true, event('{"text":"x"}', call('{"q":1}')) + event(call('{"q":1e400}'), '{"functionCall":{"name":"change_record"}}', call('{"q":-1e999}')) + finish],
    ['whole', false, whole('{"text":"x"}', call('{"q":1}'), call('{"q":1e400}'), '{"functionCall":{"name":"change_record"}}', call('{"q":-1e999}'))]
  ] as const)('%s: the k-th call out is the k-th read', async (_label, streaming, text) => {
    const out = await through(text, streaming)
    expect(out.ids).toHaveLength(4)
    expect(new Set(out.ids).size).toBe(4)
    expect(out.refused).toEqual([false, true, false, true])
  })

  it('takes the id the model sent, where it sent one', async () => {
    const out = await through(whole('{"functionCall":{"id":"mine","name":"change_record","args":{"q":1e400}}}'), false)
    expect(out.ids).toEqual(['mine'])
    expect(out.refused).toEqual([true])
  })

  it('refuses every call of an answer whose arguments stream in pieces, which the harness never asks for', async () => {
    const piece = '{"functionCall":{"name":"change_record","partialArgs":[{"jsonPath":"$.q","numberValue":1}],"willContinue":false}}'
    const out = await through(event(piece) + event(call('{"q":1}')) + finish, true)
    expect(out.refused.length).toBeGreaterThan(0)
    expect(out.refused.every(Boolean)).toBe(true)
  })

  it('reads a frame split in the middle of a number, and a line ended by a carriage return', async () => {
    const text = (event(call('{"q":1}')) + event(call('{"q":1e400}')) + finish).replace(/\n/g, '\r\n')
    const marks = lostNumbers()
    const answer: ModelCall = async () => piecesOf(text, 3)
    const fetch = relayFetch({ family: 'gemini', call: answer, signal: new AbortController().signal, marks })
    const got = await fetch(`${PLACEHOLDER_ORIGIN}/v1beta/models/m:streamGenerateContent?alt=sse`, { body: '{}' })
    // The bytes go on as they came.
    expect(await got.text()).toBe(text)
    marks.called('a')
    marks.called('b')
    expect([marks.refused('a'), marks.refused('b')]).toEqual([false, true])
  })

  // An event the provider's own parser joins from several `data:` lines is one frame here too (#452).
  describe('an event split over several data lines (#452)', () => {
    const open = '{"candidates":[{"content":{"role":"model","parts":['
    const close = ']},"index":0}]}'
    /** One event whose frame is cut between tokens into one `data:` line per piece. */
    const lines = (...pieces: string[]) => pieces.map((piece) => `data: ${piece}\n`).join('') + '\n'
    const split = lines(open, call('{"q":1}') + ',', call('{"q":1e400}') + ',', call('{"q":-1e999}'), close)

    it.each([
      ['whole', undefined],
      ['in pieces of 1 byte', 1],
      ['in pieces of 7 bytes', 7]
    ] as const)('gives each call of the joined frame its mark: %s', async (_label, size) => {
      const text = split + finish
      const marks = lostNumbers()
      const answer: ModelCall = async () => sse(text, size)
      const fetch = relayFetch({ family: 'gemini', call: answer, signal: new AbortController().signal, marks })
      const got = await fetch(`${PLACEHOLDER_ORIGIN}/v1beta/models/m:streamGenerateContent?alt=sse`, { body: '{}' })
      expect(await got.text()).toBe(text)
      for (const id of ['a', 'b', 'c']) marks.called(id)
      expect(['a', 'b', 'c'].map((id) => marks.refused(id))).toEqual([false, true, true])
    })

    it('is the same through the provider, whose own parser joins the lines the same way', async () => {
      const out = await through(split + finish, true)
      expect(out.ids).toHaveLength(3)
      expect(out.refused).toEqual([false, true, true])
    })

    it('ends an event at the blank line, so two events are never one frame', async () => {
      const text = lines(open, call('{"q":1e400}'), close) + lines(open, call('{"q":1}'), close) + finish
      const out = await through(text, true)
      expect(out.refused).toEqual([true, false])
    })

    it('joins with a newline, takes one leading space off a value, and leaves comments and other fields out', async () => {
      const marks = lostNumbers()
      const seen: string[] = []
      marks.frame = (text) => { seen.push(text) }
      const text = ': keep-alive\r\nevent: message\r\nid: 7\r\ndata:{"a":\r\ndata:  1}\r\ndata\r\n\r\ndata: {"b":2}\r\n\r\n'
      const fetch = relayFetch({ family: 'gemini', call: async () => piecesOf(text, 1), signal: new AbortController().signal, marks })
      await (await fetch(`${PLACEHOLDER_ORIGIN}/v1beta/models/m:streamGenerateContent?alt=sse`, { body: '{}' })).text()
      expect(seen).toEqual(['{"a":\n 1}\n', '{"b":2}'])
    })

    it('reads a final event that has no blank line after it, as the line alone was read before', async () => {
      const marks = lostNumbers()
      const seen: string[] = []
      marks.frame = (text) => { seen.push(text) }
      const fetch = relayFetch({ family: 'gemini', call: async () => piecesOf('data: 1\ndata: 2\n\ndata: 3\ndata: 4', 2), signal: new AbortController().signal, marks })
      await (await fetch(`${PLACEHOLDER_ORIGIN}/v1beta/models/m:streamGenerateContent?alt=sse`, { body: '{}' })).text()
      expect(seen).toEqual(['1\n2', '3\n4'])
    })

    it('keeps a carriage return that ends a chunk for the line feed that follows it', async () => {
      const marks = lostNumbers()
      const seen: string[] = []
      marks.frame = (text) => { seen.push(text) }
      const chunks = ['data: 1\r', '\ndata: 2\r\n\r', '\n', 'data: 3\r\n\r\n']
      const body = new ReadableStream<Uint8Array>({ start(controller) { for (const c of chunks) controller.enqueue(new TextEncoder().encode(c)); controller.close() } })
      const fetch = relayFetch({ family: 'gemini', call: async () => new Response(body, { status: 200, headers: { 'content-type': 'text/event-stream' } }), signal: new AbortController().signal, marks })
      await (await fetch(`${PLACEHOLDER_ORIGIN}/v1beta/models/m:streamGenerateContent?alt=sse`, { body: '{}' })).text()
      expect(seen).toEqual(['1\n2', '3'])
    })

    it('looks through a long line once, however many chunks it arrives in', async () => {
      // A line of 400 000 bytes in 100-byte chunks: scanned again from its start at each chunk, it is some 800 million characters.
      const filler = 'x'.repeat(400_000)
      const text = `: ${filler}\n` + event(call('{"q":1e400}')) + finish
      const marks = lostNumbers()
      const fetch = relayFetch({ family: 'gemini', call: async () => piecesOf(text, 100), signal: new AbortController().signal, marks })
      const started = Date.now()
      expect(await (await fetch(`${PLACEHOLDER_ORIGIN}/v1beta/models/m:streamGenerateContent?alt=sse`, { body: '{}' })).text()).toBe(text)
      expect(Date.now() - started).toBeLessThan(2000)
      marks.called('a')
      expect(marks.refused('a')).toBe(true)
    })
  })
})

// One counter serves the author's model and the critic's (loop.ts, `lost`), and each request begins a new answer (#452).
describe('the author and the critic share one reader (#452)', () => {
  const OPTIONS = { prompt: [{ role: 'user' as const, content: [{ type: 'text' as const, text: 'go' }] }], tools: [{ type: 'function' as const, name: 'change_record', description: 'Change', inputSchema: { type: 'object' as const } }] }
  const modelOn = (marks: ReturnType<typeof lostNumbers>, text: () => string) => wrapLanguageModel({
    model: createGoogleGenerativeAI({ baseURL: placeholderBase('gemini'), apiKey: 'placeholder', fetch: relayFetch({ family: 'gemini', call: async () => sse(text()), signal: new AbortController().signal, marks }) })('fixture'),
    middleware: lostNumberMiddleware(marks)
  })
  const idsOf = async (model: ReturnType<typeof modelOn>) => {
    const { stream } = await model.doStream(OPTIONS)
    const reader = stream.getReader()
    const ids: string[] = []
    for (;;) {
      const { done: ended, value } = await reader.read()
      if (ended) break
      if (value.type === 'tool-call') ids.push(value.toolCallId)
    }
    return ids
  }

  // The author's answer and the critic's are read one after the other, as the loop runs them: the critic's request
  // starts a new answer, so what the author's marked is no longer anyone's, and the critic's calls take their own marks.
  it('keeps each answer\'s marks to its own calls while their requests never overlap', async () => {
    const marks = lostNumbers()
    const author = modelOn(marks, () => event(call('{"q":1e400}'), call('{"q":1}')) + finish)
    const critic = modelOn(marks, () => event(call('{"q":2}'), call('{"q":-1e999}')) + finish)
    const authored = await idsOf(author)
    expect(authored.map((id) => marks.refused(id))).toEqual([true, false])
    const criticised = await idsOf(critic)
    expect(criticised.map((id) => marks.refused(id))).toEqual([false, true])
    // The author's next request begins its own answer again, and the critic's marks are dropped with the old one.
    const again = await idsOf(author)
    expect(again.map((id) => marks.refused(id))).toEqual([true, false])
  })

  // What the shared counter cannot do, stated as the contract it has: a request that begins while another answer is
  // still being counted drops that answer's marks, so its calls are refused rather than run on the other's marks.
  it('refuses the calls of an answer that a second request cut off, rather than marking them from the wrong one', async () => {
    const marks = lostNumbers()
    const author = modelOn(marks, () => event(call('{"q":1}')) + finish)
    const critic = modelOn(marks, () => event(call('{"q":2}')) + finish)
    const { stream } = await author.doStream(OPTIONS)
    // The critic's request is sent before the author's calls have been counted.
    expect(await idsOf(critic)).toHaveLength(1)
    const reader = stream.getReader()
    const ids: string[] = []
    for (;;) {
      const { done: ended, value } = await reader.read()
      if (ended) break
      if (value.type === 'tool-call') ids.push(value.toolCallId)
    }
    expect(ids).toHaveLength(1)
    expect(marks.refused(ids[0]!)).toBe(true)
  })
})
