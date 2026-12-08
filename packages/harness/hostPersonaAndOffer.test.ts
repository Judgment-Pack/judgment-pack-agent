/**
 * agent#412 and agent#413, each measured where it is kept: the host persona that takes the Desk's place in a
 * conversation run's system text, and the built-in tool families a run leaves out of its offer. The Go adapter
 * reads the same words (go/adapter/eino/persona_test.go, go/context/persona_test.go).
 */
import { afterEach, describe, expect, it } from 'vitest'
import { afterPolicy } from './testing/afterPolicy'
import { vercel as admittedEngine } from './engines/vercel/index'
import { CONVERSATION_SYSTEM, HOST_SYSTEM, TOOL_FAMILIES, readLeaveOutTools, readPersona } from './engines/contract'
import { EXECUTION_INSTRUCTIONS } from './execution/controller'
import { DATA_RULE } from './framing'
import { PROJECT_INSTRUCTIONS_HEADER } from './prompt'
import { configureHarness } from './host'
import { normalize } from './thinking'
import type { AssistantEvent, AssistantSession, McpToolResult, ModelCall } from './engine'

const vercel = afterPolicy(admittedEngine)

afterEach(() => configureHarness({ brief: () => undefined, memoryFor: () => undefined, projectInstructions: () => undefined }))

/** One streamed openai-compatible answer: text, or a single tool call. */
function turn(step: { text?: string; tool?: { name: string; args: unknown } }): string {
  const frame = (choices: unknown[]) => `data: ${JSON.stringify({ id: 'c', object: 'chat.completion.chunk', model: 'm', choices })}\n\n`
  const lines = [frame([{ index: 0, delta: { role: 'assistant', content: null }, finish_reason: null }])]
  if (step.tool) {
    lines.push(
      frame([{ index: 0, delta: { tool_calls: [{ index: 0, id: `call_${step.tool.name}`, type: 'function', function: { name: step.tool.name, arguments: JSON.stringify(step.tool.args) } }] }, finish_reason: null }]),
      frame([{ index: 0, delta: {}, finish_reason: 'tool_calls' }])
    )
  } else {
    lines.push(frame([{ index: 0, delta: { content: step.text ?? '' }, finish_reason: null }]), frame([{ index: 0, delta: {}, finish_reason: 'stop' }]))
  }
  lines.push('data: [DONE]\n\n')
  return lines.join('')
}

interface Asked { system: string; tools: string[] }

/** One scripted conversation: what each request offered and carried as system text, and the run's events. */
async function conversation(overrides: Partial<AssistantSession>, script: (n: number) => { text?: string; tool?: { name: string; args: unknown } }): Promise<{ asked: Asked[]; events: AssistantEvent[] }> {
  const asked: Asked[] = []
  const call: ModelCall = async (_suffix, request) => {
    const body = JSON.parse(request.body) as { messages: { role: string; content: unknown }[]; tools?: { function: { name: string } }[] }
    const system = body.messages.find((message) => message.role === 'system')?.content
    asked.push({ system: typeof system === 'string' ? system : '', tools: (body.tools ?? []).map((tool) => tool.function.name) })
    return new Response(turn(script(asked.length)), { status: 200, headers: { 'content-type': 'text/event-stream' } })
  }
  const input: AssistantSession = {
    prompt: 'Say hello.', testPrompt: '', tools: [], hostTools: [], allowConversation: true, interactive: true,
    context: { currentRequest: { message: 'Say hello.', input: 'Say hello.' } },
    callTool: async (): Promise<McpToolResult> => ({ content: [{ type: 'text', text: '{"status":"ok"}' }] }),
    model: { family: 'openai-compatible', model: 'a-model', call }, thinking: normalize('off', 'openai-compatible'),
    signal: new AbortController().signal, ...overrides
  }
  const events: AssistantEvent[] = []
  for await (const event of vercel.start(input)) if (event.type !== 'usage') events.push(event)
  return { asked, events }
}

const hello = () => ({ text: 'Hello.' })
const PROJECT = 'Answer as the help line of a synthetic shop; keep it short.'

describe('the host persona (agent#412)', () => {
  it('replaces only the Desk persona; the data rule and the project instructions follow it in order', async () => {
    configureHarness({ projectInstructions: () => PROJECT })
    const desk = (await conversation({}, hello)).asked[0]!
    const host = (await conversation({ persona: 'host' }, hello)).asked[0]!
    // The default is today's system text.
    expect(desk.system.startsWith(CONVERSATION_SYSTEM + DATA_RULE)).toBe(true)
    expect(desk.system.indexOf('\n' + EXECUTION_INSTRUCTIONS)).toBeGreaterThan(CONVERSATION_SYSTEM.length + DATA_RULE.length)
    // The option: no Desk persona; the neutral line, the data rule, the project instructions, in that order.
    expect(host.system).not.toContain('judgment-pack desk')
    expect(host.system).not.toContain('authoring')
    expect(host.system).not.toContain(CONVERSATION_SYSTEM.slice(0, 60))
    const at = [HOST_SYSTEM, DATA_RULE, PROJECT_INSTRUCTIONS_HEADER, PROJECT].map((part) => host.system.indexOf(part))
    expect(at[0]).toBe(0)
    expect(at.every((index, i) => index >= 0 && (i === 0 || index > at[i - 1]!))).toBe(true)
    // Everything else is the default's, byte for byte, and the offer is the same.
    expect(desk.system.replace(CONVERSATION_SYSTEM, HOST_SYSTEM)).toBe(host.system)
    expect(host.tools).toEqual(desk.tools)
  })

  it('refuses an unknown persona and an unknown family before any request', async () => {
    for (const bad of [{ persona: 'desk' }, { persona: 'Host' }, { leaveOutTools: ['edit'] }, { leaveOutTools: ['plan', 'all'] }, { leaveOutTools: [''] }]) {
      const { asked, events } = await conversation(bad as unknown as Partial<AssistantSession>, hello)
      expect(asked).toEqual([])
      expect(events.map((event) => event.type)).toEqual(['error', 'end'])
      expect(events[0]).toMatchObject({ failure: { code: 'configuration', source: 'context' } })
    }
    expect(() => readPersona('host')).not.toThrow()
    expect(() => readPersona(undefined)).not.toThrow()
    expect([...readLeaveOutTools(undefined)]).toEqual([])
  })
})

describe('built-in tool families left out of the offer (agent#413)', () => {
  const FAMILY_TOOLS: Record<string, string[]> = {
    edits: ['propose_edit', 'propose_delete', 'propose_insert', 'undo_edit'],
    remember: ['remember'],
    review: ['request_review'],
    plan: ['update_plan', 'complete_plan_step'],
    budget: ['request_budget_increase']
  }
  const PROBES: Record<string, { name: string; args: unknown }> = {
    edits: { name: 'propose_edit', args: { document: 'x', find: 'a', replace: 'b' } },
    remember: { name: 'remember', args: { content: 'a fact' } },
    review: { name: 'request_review', args: { reason: 'look again' } },
    plan: { name: 'update_plan', args: { explanation: 'Inspect.', plan: [{ step: 'Inspect', status: 'pending' }] } },
    budget: { name: 'request_budget_increase', args: { reason: 'more', nextStep: 'finish' } }
  }

  it('offers today’s tools and system text with nothing left out', async () => {
    const today = (await conversation({}, hello)).asked[0]!
    for (const names of Object.values(FAMILY_TOOLS)) for (const name of names) expect(today.tools).toContain(name)
    for (const none of [[], undefined]) {
      const again = (await conversation({ leaveOutTools: none }, hello)).asked[0]!
      expect(again).toEqual(today)
    }
    expect(today.system).toContain('TASK EXECUTION')
  })

  it.each(TOOL_FAMILIES)('leaves %s out alone: its tools and, for plan, the TASK EXECUTION paragraph', async (family) => {
    const today = (await conversation({}, hello)).asked[0]!
    const { asked, events } = await conversation({ leaveOutTools: [family] }, (n) => (n === 1 ? { tool: PROBES[family]! } : { text: 'Done.' }))
    expect(asked.length).toBeGreaterThanOrEqual(2)
    expect(asked[0]!.tools).toEqual(today.tools.filter((name) => !FAMILY_TOOLS[family]!.includes(name)))
    expect(asked[0]!.system.includes('TASK EXECUTION')).toBe(family !== 'plan')
    if (family !== 'plan') expect(asked[0]!.system).toBe(today.system)
    else expect(asked[0]!.system).toBe(today.system.replace('\n' + EXECUTION_INSTRUCTIONS, ''))
    // A call to a tool left out is refused as an unoffered one, never run.
    const result = events.find((event) => event.type === 'tool_result' && event.name === PROBES[family]!.name)
    expect(result, family).toMatchObject({ type: 'tool_result', isError: true })
    expect((result as { text: string }).text).toMatch(/refused/i)
  })

  it('ends at its request limit without budget as it does when an increase is refused', async () => {
    const kinds = (events: AssistantEvent[]) => events.map((event) => event.type).filter((type) => ['budget_paused', 'end', 'error'].includes(type))
    const tool = { name: 'get_schema', _meta: { operation: 'read', effect: 'read' } as const, description: 'd', inputSchema: { type: 'object', properties: {} } }
    const common = { tools: [tool], context: { currentRequest: { message: 'Say hello.', input: 'Say hello.' }, requestCap: 3 } }
    const looking = () => ({ tool: { name: 'get_schema', args: {} } })
    const today = await conversation(common, looking)
    const without = await conversation({ ...common, leaveOutTools: ['budget'] }, looking)
    expect(kinds(today.events)).toEqual(['budget_paused', 'end'])
    expect(kinds(without.events)).toEqual(kinds(today.events))
    expect(without.asked[0]!.tools).not.toContain('request_budget_increase')
    expect(without.asked[0]!.tools).toContain('get_schema')
    expect(without.events.find((event) => event.type === 'budget_paused')).toMatchObject({ checkpoint: { status: 'paused', used: 3, limit: 3 } })
  })
})
