/**
 * The one seam between the AI SDK and the desk: a `fetch` the SDK is given and
 * the desk's capability behind it.
 *
 * The SDK's providers are built with a **placeholder origin the adapter never
 * resolves** and this function as their `fetch`. So the SDK composes an
 * absolute URL, as it always does, and what it composes is reduced here to the
 * path suffix `session.model.call` admits — the desk builds the address, adds
 * this chassis' session token, and the relay attaches the model credential on
 * the far side. Nothing in this adapter holds a URL with the desk's origin in
 * it, and no engine code calls `globalThis.fetch`: the conformance session
 * seals it for the duration of every run.
 *
 * Three things happen here that the SDK must not be trusted to do:
 *
 * - **the address is checked**, twice over. Anything that is not a path under
 *   the placeholder origin is refused, and so is a query of any kind. The
 *   desk's capability refuses both again — a suffix rule mirrored from the
 *   chassis — and both layers are tested, because "the SDK would never do
 *   that" is a premise and not a rule;
 * - **the credential is stripped.** `createAnthropic` throws `LoadAPIKeyError`
 *   in a browser with no key (`loadApiKey`, reached from its `getHeaders`), so
 *   the provider is handed a placeholder that never leaves this function. Every
 *   header outside the protocol's own is dropped here, and the desk's
 *   capability drops everything outside its own allow-list again;
 * - **the answer is presented in the framing the SDK asked for.** See below.
 */
import { isCancelled, isEventStream, withAbort } from '../contract'
import { authoredFailure, failureError } from '../../failures'
import { TIER_MEMBERS, isTruncatedSignature } from '../../thinking'
import type { EndpointKind } from '../../host'
import type { ModelCall } from '../../engine'
import type { ReasoningField } from '../../capabilities'
import type { LostNumbers } from './lostNumbers'

/**
 * The origin the SDK composes against, and which nothing ever resolves.
 *
 * `.invalid` is reserved by RFC 2606 precisely so a placeholder cannot reach
 * anything: if this ever escaped to a real `fetch` it would fail rather than
 * arrive somewhere. The per-family base below is chosen so that the path the
 * SDK composes **is** the suffix the desk's own providers use — the
 * OpenAI-compatible model posts to `<base>/chat/completions` and the Anthropic
 * model to `<base>/messages` — so both engines address the relay identically
 * and the chassis sees one route.
 */
export const PLACEHOLDER_ORIGIN = 'https://relay.invalid'

/** The base each family's provider is constructed with. */
export function placeholderBase(family: EndpointKind): string {
  // `v1/messages` after the relay's mount point, which is where the chassis'
  // own probe sends an Anthropic request; `chat/completions` for the
  // OpenAI-compatible one; and `v1beta/models/<model>:<method>` for the native
  // Gemini wire, whose base is the version segment because the model and the
  // method are both part of the address.
  if (family === 'anthropic') return `${PLACEHOLDER_ORIGIN}/v1`
  if (family === 'gemini') return `${PLACEHOLDER_ORIGIN}/v1beta`
  return PLACEHOLDER_ORIGIN
}

/**
 * The one query a provider may compose, per family — the desk's mirror of the
 * mirror, at the layer where an SDK's URL is reduced to a suffix.
 *
 * The Gemini provider asks for its stream with `?alt=sse` and has nowhere else
 * to put it. Every other query on every family is refused rather than dropped:
 * the relay's own rule is that the desk's token is the only parameter it
 * accepts, and a provider that appended one of its own must fail here rather
 * than have this desk quietly decide what it meant.
 */
function admittedSearch(family: EndpointKind): string {
  return family === 'gemini' ? '?alt=sse' : ''
}

/** The refusal every address this wrapper will not send carries. */
export const ADDRESS_REFUSED =
  'the assistant engine addressed something other than the desk’s relay; the request was not made'

/**
 * The headers a model request may carry out of this adapter.
 *
 * An allow-list rather than a list of credential names to strip, for the reason
 * the chassis gives at length: `X-Auth-Token`, `X-Amz-Security-Token`,
 * `Ocp-Apim-Subscription-Key` and whatever a gateway invents next walk straight
 * through a denylist. `x-api-key` — the placeholder `createAnthropic` insists
 * on — is absent rather than deleted, so there is no second rule to keep in
 * step with this one. `authorization` likewise: `createOpenAICompatible` omits
 * it when it has no key, and this list is why that is a convenience and not the
 * guard.
 */
const PROTOCOL_HEADERS: readonly string[] = [
  'accept',
  'content-type',
  'anthropic-version',
  'anthropic-beta',
  'openai-beta'
]

/**
 * Which provider metadata a reasoning part's signature is under, per family.
 *
 * Two wires sign a model's reasoning and the SDK surfaces each under its own
 * provider key with its own member name — `anthropic.signature` and
 * `google.thoughtSignature`. A table rather than two branches, because the
 * ledger, the comparison and the rebuild all have to agree about where to look,
 * and a third wire is one row.
 */
const SIGNATURE_AT: Partial<Record<EndpointKind, { provider: string; member: string }>> = {
  anthropic: { provider: 'anthropic', member: 'signature' },
  gemini: { provider: 'google', member: 'thoughtSignature' }
}

/** Whether this family signs reasoning at all, and so has a ledger to keep. */
export function signsReasoning(family: EndpointKind): boolean {
  return SIGNATURE_AT[family] !== undefined
}

/** The signature one stream part carried, or `undefined`. */
export function signatureOf(family: EndpointKind, part: unknown): string | undefined {
  const at = SIGNATURE_AT[family]
  if (at === undefined) return undefined
  const metadata = (part as { providerMetadata?: Record<string, Record<string, unknown>> })
    .providerMetadata?.[at.provider]
  const carried = metadata?.[at.member]
  return typeof carried === 'string' ? carried : undefined
}

/**
 * The path suffix, or nothing where this is not an address this desk will send
 * to.
 *
 * **The suffix is what follows the placeholder origin, and the family's base is
 * a second check on top of it.** So the address the desk composes is the same
 * one each protocol documents — `chat/completions`, `v1/messages` — and a
 * provider that reached for some other path under the same origin, or for a
 * different origin altogether, is refused rather than sent.
 */
export function suffixOf(url: string, base: string, family: EndpointKind): string | undefined {
  let parsed: URL
  try {
    parsed = new URL(url)
  } catch {
    return undefined
  }
  // **Byte equality against one literal**, which is the whole of the exception:
  // `?alt=json`, `?alt=sse&x=1` and a second copy each fail this and nothing is
  // sent. A fragment is refused on every family.
  if (parsed.search !== admittedSearch(family) && parsed.search !== '') return undefined
  if (parsed.hash !== '') return undefined
  if (!url.startsWith(`${base}/`)) return undefined
  const suffix = url.slice(PLACEHOLDER_ORIGIN.length + 1)
  // The query travels **inside the suffix**, because the suffix is the whole of
  // what the desk's capability is asked for and that capability re-checks both
  // halves against the chassis' own rule before an address is built.
  return suffix === '' || suffix.startsWith('?') ? undefined : suffix
}

/** Header names and values as a plain record, whatever shape they arrived in. */
function headerRecord(headers: HeadersInit | undefined): Record<string, string> {
  const record: Record<string, string> = {}
  if (headers === undefined) return record
  if (typeof Headers !== 'undefined' && headers instanceof Headers) {
    headers.forEach((value, name) => {
      record[name] = value
    })
    return record
  }
  if (Array.isArray(headers)) {
    for (const [name, value] of headers) record[String(name)] = String(value)
    return record
  }
  for (const [name, value] of Object.entries(headers)) record[name] = String(value)
  return record
}

/**
 * A whole JSON answer, presented in the streaming framing the same protocol
 * defines.
 *
 * **The defect this closes is the SDK's, and it is a real one.** The desk
 * requires an engine to read the answer it *got* rather than the answer it
 * asked for — an endpoint may ignore `stream`, and a gateway that buffers is an
 * ordinary deployment. `streamText` chooses its response handler when it
 * chooses to stream: the answer is fed to an event-source parser whatever came
 * back, so a JSON object yields no events at all and the run ends with
 * `AI_InvalidResponseDataError` on the OpenAI-compatible path and
 * `AI_NoOutputGeneratedError` on the Anthropic one. Both were measured on the
 * shipped release; the desk's conformance session has a leg for each.
 *
 * So the adapter closes it where it can be closed without a second request: the
 * answer is re-framed into the events the same protocol would have sent. This
 * is the only wire knowledge in the adapter, it is confined to answers the
 * endpoint did not stream, and it is exercised by two of the four conformance
 * legs.
 */
export function reframe(family: EndpointKind, payload: unknown): string {
  if (family === 'anthropic') return anthropicEvents(payload)
  if (family === 'gemini') return geminiEvents(payload)
  return openAiChunks(payload)
}

/**
 * A whole Gemini answer, in the framing `?alt=sse` would have used.
 *
 * **One event, because that is what the wire's streaming form is**: each event
 * carries a whole `GenerateContentResponse`, and a single-chunk stream is the
 * shape an answer with nothing to split across chunks already has. There is no
 * terminal sentinel to write — the stream ends when the body does — and no
 * per-part event grammar to reproduce, so this is the smallest of the three
 * re-framings and the only one that rewrites nothing at all.
 */
function geminiEvents(payload: unknown): string {
  return `data: ${JSON.stringify(payload ?? {})}\n\n`
}

interface OpenAiWhole {
  id?: string
  created?: number
  model?: string
  choices?: {
    index?: number
    message?: {
      role?: string
      content?: string | null
      tool_calls?: { id?: string; type?: string; function?: { name?: string; arguments?: string } }[]
      /** Both vendor names, because an endpoint may use either. */
      reasoning_content?: string | null
      reasoning?: string | null
    }
    finish_reason?: string | null
  }[]
  usage?: unknown
}

function openAiChunks(payload: unknown): string {
  const whole = (payload ?? {}) as OpenAiWhole
  const head = { id: whole.id, created: whole.created, model: whole.model }
  const lines: string[] = []
  const frame = (choices: unknown[], usage?: unknown) =>
    lines.push(
      `data: ${JSON.stringify({
        ...head,
        object: 'chat.completion.chunk',
        choices,
        ...(usage === undefined ? {} : { usage })
      })}\n\n`
    )
  const choices = whole.choices ?? []
  for (const choice of choices) {
    const message = choice.message ?? {}
    const delta: Record<string, unknown> = {}
    if (message.role !== undefined) delta.role = message.role
    if (message.content !== undefined) delta.content = message.content
    // **Reasoning survives the re-framing.** A gateway that buffers a thinking
    // answer must not cost the session its reasoning, and an adapter that
    // dropped it here would look exactly like an endpoint that sent none.
    if (message.reasoning_content != null) delta.reasoning_content = message.reasoning_content
    if (message.reasoning != null) delta.reasoning = message.reasoning
    if (message.tool_calls !== undefined) {
      // The one member a chunk carries and a whole message does not: the index
      // that lets deltas be reassembled. It is the position in this array.
      delta.tool_calls = message.tool_calls.map((call, index) => ({ index, ...call }))
    }
    frame([{ index: choice.index ?? 0, delta, finish_reason: null }])
    frame([{ index: choice.index ?? 0, delta: {}, finish_reason: choice.finish_reason ?? 'stop' }])
  }
  if (choices.length === 0) frame([{ index: 0, delta: {}, finish_reason: 'stop' }])
  if (whole.usage !== undefined) frame([], whole.usage)
  lines.push('data: [DONE]\n\n')
  return lines.join('')
}

interface AnthropicWhole {
  content?: {
    type?: string
    text?: string
    id?: string
    name?: string
    input?: unknown
    /** A thinking block's own two members. */
    thinking?: string
    signature?: string
    /** A redacted block's. */
    data?: string
  }[]
  stop_reason?: string | null
  stop_sequence?: string | null
  usage?: { output_tokens?: number }
}

function anthropicEvents(payload: unknown): string {
  const whole = (payload ?? {}) as AnthropicWhole
  const { content, ...message } = whole as Record<string, unknown> & AnthropicWhole
  const blocks = Array.isArray(content) ? content : []
  const lines: string[] = []
  const event = (name: string, object: Record<string, unknown>) =>
    lines.push(`event: ${name}\ndata: ${JSON.stringify({ type: name, ...object })}\n\n`)

  event('message_start', { message: { ...message, content: [] } })
  blocks.forEach((block, index) => {
    if (block.type === 'thinking') {
      // The block's own event grammar, so the SDK reads it as reasoning and
      // carries its signature rather than reading a thinking block as prose.
      event('content_block_start', { index, content_block: { type: 'thinking', thinking: '' } })
      event('content_block_delta', {
        index,
        delta: { type: 'thinking_delta', thinking: block.thinking ?? '' }
      })
      event('content_block_delta', {
        index,
        delta: { type: 'signature_delta', signature: block.signature ?? '' }
      })
      event('content_block_stop', { index })
      return
    }
    if (block.type === 'redacted_thinking') {
      event('content_block_start', {
        index,
        content_block: { type: 'redacted_thinking', data: block.data ?? '' }
      })
      event('content_block_stop', { index })
      return
    }
    if (block.type === 'tool_use') {
      event('content_block_start', {
        index,
        content_block: { type: 'tool_use', id: block.id, name: block.name, input: {} }
      })
      event('content_block_delta', {
        index,
        delta: { type: 'input_json_delta', partial_json: JSON.stringify(block.input ?? {}) }
      })
    } else {
      event('content_block_start', { index, content_block: { type: 'text', text: '' } })
      event('content_block_delta', {
        index,
        delta: { type: 'text_delta', text: block.text ?? '' }
      })
    }
    event('content_block_stop', { index })
  })
  event('message_delta', {
    delta: { stop_reason: whole.stop_reason ?? null, stop_sequence: whole.stop_sequence ?? null },
    // Required by the protocol on this event, and by the SDK's own schema.
    usage: { output_tokens: whole.usage?.output_tokens ?? 0 }
  })
  event('message_stop', {})
  return lines.join('')
}

/**
 * What signatures came in, so that what goes back out can be compared with them.
 *
 * **`vercel/ai#19663`, answered where the desk can answer it.** An Anthropic
 * thinking signature split across two `signature_delta` events reaches the SDK
 * as two `reasoning-delta` parts, each carrying a *whole* signature in its
 * provider metadata — and the last one wins when the assistant message is
 * rebuilt. What then goes back is half a signature, and a thinking block with a
 * half signature is a request the endpoint refuses.
 *
 * This desk cannot make the SDK reassemble it. What it can do is **notice**:
 * the fragments are concatenated here, the outgoing body is compared against
 * the result, and a block whose signature is a strict prefix or suffix of what
 * arrived is removed rather than sent. The rule is `assistant/thinking.ts`'s;
 * the wire shape is this file's, because this is where the desk already knows
 * one.
 */
/** One block this endpoint signed, and where it was signed. */
export interface SignedBlock {
  /** Which conversation: the main loop is 0, the critic is 1. */
  conversation: number
  /** Which turn of that conversation. */
  turn: number
  /** The block's own id within the turn, as the SDK keys its reasoning parts. */
  block: string
  signature: string
}

export interface SignatureLedger {
  /** One fragment, for one reasoning block of the turn in progress. */
  fragment(id: string, signature: string): void
  /**
   * A turn ended: what was in progress is whole.
   *
   * **The block ids repeat.** On the Anthropic wire a reasoning part is keyed
   * by its index in the message, so every turn starts again at `0` — and a
   * ledger that kept accumulating under that key concatenated one turn's
   * signature onto the next, then reported the next turn's *whole* signature as
   * a fragment of the pair. Measured: it degraded a perfectly good session on
   * its third turn. A turn boundary is where a block's signature is finished.
   */
  boundary(): void
  /**
   * A **new conversation** begins: the refutation pass.
   *
   * The critic's history carries none of the main loop's blocks, correctly, so
   * comparing what it sends against the loop's signatures would compare a first
   * block against a signature from another conversation entirely.
   */
  conversation(): void
  /** The blocks this conversation signed, in the order they were signed. */
  signed(): SignedBlock[]
}

export function signatureLedger(): SignatureLedger {
  const inFlight = new Map<string, string>()
  const done: SignedBlock[] = []
  let conversation = 0
  let turn = 0
  const settle = () => {
    // **Duplicates are kept, because two blocks are two blocks.** A ledger that
    // held distinct signatures collapsed `abcdef, abcdef, uvwxyz` into two
    // entries, and a third block that came back as `uvw` was then compared
    // against the second entry — or against nothing at all — and sent.
    for (const [block, signature] of inFlight) {
      if (signature !== '') done.push({ conversation, turn, block, signature })
    }
    inFlight.clear()
    turn += 1
  }
  return {
    fragment(id, signature) {
      if (signature === '') return
      const before = inFlight.get(id) ?? ''
      // A fragment repeated is not a fragment appended: the SDK emits the same
      // whole signature again where the endpoint sent one event, and doubling
      // it would invent a truncation that never happened.
      inFlight.set(id, before.endsWith(signature) ? before : before + signature)
    },
    boundary: settle,
    conversation() {
      settle()
      conversation += 1
      turn = 0
    },
    signed() {
      settle()
      return done.filter((entry) => entry.conversation === conversation)
    }
  }
}

/** One signed block on either wire, as far as this file needs to know. */
interface WireBlock {
  type?: string
  signature?: unknown
  thought?: unknown
  thoughtSignature?: unknown
  functionCall?: unknown
}

/**
 * Where a signed block lives in each wire's request body, and what one looks
 * like — the one place this file knows either shape.
 *
 * `messages[].content[]` of `{type: "thinking", signature}` on Anthropic;
 * `contents[].parts[]` of `{thought: true, thoughtSignature}` on Gemini. Two
 * readers, one comparison: the k-th signed block back is compared with the k-th
 * block signed and with no other, whichever wire it is.
 */
interface SignedShape {
  /** The message-or-content list on the request body. */
  turns(payload: Record<string, unknown>): { holder: Record<string, unknown>; key: string }[]
  /** Whether one item of that list is a signed block, and its signature. */
  signature(block: WireBlock): string | undefined
  /** Take the tier off, wherever this wire puts it, and put back what is asked now. */
  retier(payload: Record<string, unknown>, members: Record<string, unknown> | null): void
}

const SIGNED: Partial<Record<EndpointKind, SignedShape>> = {
  anthropic: {
    turns: (payload) =>
      ((payload.messages ?? []) as Record<string, unknown>[])
        .filter((message) => Array.isArray(message?.content))
        .map((message) => ({ holder: message, key: 'content' })),
    signature: (block) =>
      block?.type === 'thinking' && typeof block.signature === 'string'
        ? block.signature
        : undefined,
    retier: (payload, members) => {
      // `max_tokens` stays as composed: the protocol requires one on every
      // request, and one larger than a degraded session needs is legal.
      for (const member of TIER_MEMBERS) delete payload[member]
      Object.assign(payload, members ?? {})
    }
  },
  gemini: {
    turns: (payload) =>
      ((payload.contents ?? []) as Record<string, unknown>[])
        .filter((content) => Array.isArray(content?.parts))
        .map((content) => ({ holder: content, key: 'parts' })),
    // **Two kinds of part carry a signature on this wire, and only one of them
    // was read.** Gemini signs a thought summary, and — in function calling,
    // which is the whole of what this desk does — the **first `functionCall`
    // part** of a turn, leaving later parallel calls unsigned. A scanner that
    // looked only at `thought === true` never compared the signature the wire
    // actually sends, so a truncated one would have gone back unnoticed.
    signature: (block) =>
      typeof block?.thoughtSignature === 'string' &&
      (block.thought === true || block.functionCall !== undefined)
        ? block.thoughtSignature
        : undefined,
    retier: (payload, members) => {
      // The tier lives one level down on this wire, so the strip does too — and
      // `generationConfig` itself stays, because it is the request's own
      // settings object and not the tier.
      const config = (payload.generationConfig ?? {}) as Record<string, unknown>
      for (const member of TIER_MEMBERS) delete config[member]
      Object.assign(config, members ?? {})
      payload.generationConfig = config
    }
  }
}

/**
 * The request this desk will actually send, once a truncated signature has been
 * found in the one the SDK composed.
 *
 * **A filter was not enough, and this is the difference.** Removing the damaged
 * block leaves a request that still *asks for thinking* while no longer
 * carrying a signed block it was given — which is a continuation a real
 * endpoint may refuse outright. And the body was composed before the slot
 * degraded, so it still carried the tier member the desk had by then stopped
 * asking for.
 *
 * So the request is **rebuilt** rather than filtered: the damaged block is
 * removed, every member the table can use to ask for thinking is taken off, and
 * whatever the slot says *now* is put back — which, after a truncation, is
 * nothing. `max_tokens` stays as composed: the protocol requires one on every
 * Anthropic request, and one larger than a degraded session needs is legal.
 *
 * Removing the block is the only honest repair for the block itself: the desk
 * holds the whole signature but the *text* it belongs to came through the SDK's
 * own accumulation, so putting the whole signature back would be this desk
 * asserting that a block it did not reassemble is intact.
 */
export function withoutTruncatedThinking(
  family: EndpointKind,
  body: string,
  ledger: SignatureLedger,
  /** What the slot asks for **after** the degrade. Null where it asks nothing. */
  membersAfter: () => Record<string, unknown> | null = () => null
): { body: string; truncated: string } {
  const shape = SIGNED[family]
  if (shape === undefined) return { body, truncated: '' }
  const signed = ledger.signed()
  if (signed.length === 0) return { body, truncated: '' }
  let payload: Record<string, unknown>
  try {
    payload = JSON.parse(body) as Record<string, unknown>
  } catch {
    return { body, truncated: '' }
  }
  let found = ''
  // **The block's identity is (conversation, turn, block), and position is how
  // the two histories are lined up.** The ledger holds one entry per signed
  // block of *this* conversation, in the order the endpoint signed them, and
  // the outgoing history carries the same blocks in the same order — so the
  // k-th block back is compared with the k-th block signed and with no other.
  // Comparing against every signature ever ledgered threw away a later block
  // whose own signature was legitimately shorter; collapsing duplicates left a
  // later block compared against the wrong entry, or against none.
  let at = 0
  for (const turn of shape.turns(payload)) {
    const blocks = turn.holder[turn.key] as unknown[]
    const kept = blocks.filter((item) => {
      const carried = shape.signature(item as WireBlock)
      if (carried === undefined) return true
      const sent = signed[at]
      at += 1
      // A block this desk never saw signed is somebody else's business.
      if (sent === undefined || !isTruncatedSignature(sent.signature, carried)) return true
      found =
        'the SDK carried a thinking signature back as a fragment of the one the endpoint sent ' +
        '(vercel/ai#19663); the block was removed and the request rebuilt without the tier'
      return false
    })
    if (kept.length !== blocks.length) turn.holder[turn.key] = kept
  }
  if (found === '') return { body, truncated: '' }
  // The rebuild. `membersAfter` is read here, after the caller has told the
  // slot — so what goes back on is what the desk is asking for now.
  shape.retier(payload, membersAfter())
  return { body: JSON.stringify(payload), truncated: found }
}

/**
 * The `fetch` the SDK's providers are given, and the whole of an engine's reach
 * to a model.
 *
 * `call` is captured when the adapter is built rather than read at call time,
 * for the same reason the desk's own capability captures `fetch`: the
 * conformance session replaces every network global with a throwing sentinel
 * for the duration of a run, and this must still work while an engine that
 * reached for one does not.
 */
export function relayFetch(options: {
  family: EndpointKind
  call: ModelCall
  /** The run's own signal: every await below is bounded by it. */
  signal: AbortSignal
  /** What came in, for the outgoing body to be compared against. */
  ledger?: SignatureLedger
  /**
   * Said once, where a signature came back short — and **awaited**.
   *
   * The slot changes at the moment this is called, and the request that leaves
   * a moment later is already the degraded one. So the line a person reads has
   * to be on the stream by then: awaiting it here is what keeps the tab from
   * saying `thinking on` about a request that carries none, for as long as that
   * request takes to answer — or for ever, if it hangs.
   */
  onTruncated?: (reason: string) => void | Promise<void>
  /**
   * What the slot asks for, read **after** `onTruncated` has been told.
   *
   * The body was composed before the degrade; this is how the request that
   * actually leaves carries what the desk is asking for now rather than what it
   * was asking for a moment ago.
   */
  membersNow?: () => Record<string, unknown> | null
  /**
   * The member an OpenAI-compatible endpoint streams its reasoning in, where its
   * capability record pins one (agent#4): only that member is read as
   * reasoning, and reasoning is carried back under it. Null or absent: read as
   * the SDK reads it.
   */
  reasoningField?: ReasoningField | null
  /**
   * The endpoint answers whole whatever it is asked (agent#4): it is asked for a
   * whole answer, and the answer is re-framed into the stream the SDK reads.
   */
  wholeAnswer?: boolean
  /**
   * Where a Gemini answer is read for the calls whose numbers the provider will lose (#286). Read on the
   * Gemini wire only: another family's answer passes as it always has.
   */
  marks?: LostNumbers
}): typeof fetch {
  const base = placeholderBase(options.family)
  const run = options.signal
  const marks = options.family === 'gemini' ? options.marks : undefined
  const send = async (input: unknown, init?: RequestInit): Promise<Response> => {
    const suffix = typeof input === 'string' ? suffixOf(input, base, options.family) : undefined
    if (suffix === undefined) throw new Error(ADDRESS_REFUSED)
    const headers: Record<string, string> = {}
    for (const [name, value] of Object.entries(headerRecord(init?.headers))) {
      if (PROTOCOL_HEADERS.includes(name.toLowerCase())) headers[name] = value
    }
    const composed = init?.body
    if (typeof composed !== 'string') {
      throw new Error('a model request body must be the JSON text the SDK composed')
    }
    // **Checked before it leaves, not after it is refused.** See
    // `withoutTruncatedThinking`.
    //
    // **The order is the whole of it.** The slot is told first, and the body is
    // rebuilt from what it says afterwards — so the request that leaves is not
    // the one composed before the desk changed its mind.
    let body = composed
    let truncated = ''
    if (signsReasoning(options.family) && options.ledger !== undefined) {
      const looked = withoutTruncatedThinking(options.family, composed, options.ledger, () => null)
      if (looked.truncated !== '') {
        truncated = looked.truncated
        // **Told, and heard, before the request goes.** See `onTruncated`.
        await options.onTruncated?.(truncated)
        body = withoutTruncatedThinking(
          options.family,
          composed,
          options.ledger,
          () => options.membersNow?.() ?? null
        ).body
      }
    }
    // What the SDK asked for, before the record's quirks change what is sent.
    const sdkStreams = asksToStream(options.family, suffix, composed)
    // A new answer is read from its first frame: what the last one marked is no longer anyone's.
    marks?.begin()
    const pinned = options.family === 'openai-compatible' ? (options.reasoningField ?? null) : null
    if (pinned === 'reasoning') body = carriedAs(body, pinned)
    let address = suffix
    if (options.wholeAnswer === true && sdkStreams) ({ suffix: address, body } = askedWhole(options.family, address, body))
    // **Bounded by the run's own signal**, and a thunk, so a closed run makes no
    // request at all. The desk's capability is handed the signal too — an abort
    // has to reach the request the desk actually made — but a capability that
    // ignored it could otherwise hold this open.
    const answered = await withAbort(
      () =>
        options.call(address, {
          headers,
          body,
          signal: (init?.signal ?? options.signal) ?? undefined
        }),
      run
    )
    if (!answered.ok) return answered
    if (isEventStream(answered)) {
      const streamed = pinned === null ? answered : pinnedStream(answered, pinned)
      return marks === undefined ? streamed : readCalls(streamed, marks)
    }
    // The SDK asked to stream and the endpoint answered whole. See `reframe`.
    if (!sdkStreams) return marks === undefined ? answered : await readWholeCalls(answered, marks, run)
    // Reading a body is an await on the world like any other: a stalled body
    // must not outlive the run it belongs to.
    //
    // **What cannot be read is reported, not handed on** (agent#3). The body is
    // spent once it has been read, so an answer that broke while it was read,
    // or is not JSON, was handed to the SDK unreadable and reported as an
    // unknown failure. A body that broke is the connection ending before the
    // answer did; one that is not JSON is an answer with nothing usable in it.
    const text = await withAbort(() => answered.text(), run).catch((cause: unknown) => {
      if (isCancelled(cause)) throw cause
      throw failureError('connection-lost', 'model')
    })
    let payload: unknown
    try {
      payload = JSON.parse(text)
    } catch {
      throw authoredFailure('invalid-response', 'the endpoint answered whole where a stream was asked for, and its answer is not complete JSON', 'model')
    }
    if (pinned !== null) unpin(payload, 'message', pinned)
    // Before `reframe` writes it out: an infinity is `null` in what the SDK is handed.
    marks?.answer(payload, true)
    return new Response(reframe(options.family, payload), {
      status: answered.status,
      statusText: answered.statusText,
      headers: { 'content-type': 'text/event-stream' }
    })
  }
  return send as unknown as typeof fetch
}

/**
 * A Gemini stream, its events read for the calls whose numbers the provider will lose (#286), and passed on
 * as they came.
 *
 * **An event is read as the SSE specification reads it, and as the provider's own parser does**: its `data:`
 * lines are joined with a newline, and the event ends at a blank line. A frame a provider split over several
 * `data:` lines is therefore one frame here, and its calls get their marks (#452). The event is read before
 * the bytes that end it go on, so the mark for a call is made before the provider can read the event that
 * holds it. A line is whole where its line ending has arrived (a `\r` that ends a chunk waits for a `\n` that
 * may follow it); the last line and the last event, with none, are read when the stream ends. The bytes are
 * never changed.
 *
 * The scan for a line ending resumes where the last one stopped, so a very long line that arrives in many
 * chunks is looked through once.
 */
function readCalls(answered: Response, marks: LostNumbers): Response {
  if (answered.body === null) return answered
  const decoder = new TextDecoder()
  let held = ''
  // Where the next scan for a line ending starts: nothing before it is one.
  let scanned = 0
  let event: string[] = []
  const dispatch = () => {
    if (event.length > 0) marks.frame(event.join('\n'))
    event = []
  }
  const read = (line: string) => {
    if (line === '') return dispatch()
    // `data` alone is a data line with an empty value; a value loses one leading space, as the specification has it.
    if (line === 'data') event.push('')
    else if (line.startsWith('data:')) event.push(line.slice(line.charCodeAt(5) === 32 ? 6 : 5))
  }
  const body = answered.body.pipeThrough(
    new TransformStream<Uint8Array, Uint8Array>({
      transform(chunk, controller) {
        held += decoder.decode(chunk, { stream: true })
        let start = 0
        let at = scanned
        while (at < held.length) {
          const code = held.charCodeAt(at)
          if (code === 10) {
            read(held.slice(start, at))
            start = ++at
          } else if (code === 13) {
            // A carriage return at the end of what has arrived may be the first half of `\r\n`.
            if (at + 1 >= held.length) break
            read(held.slice(start, at))
            at += held.charCodeAt(at + 1) === 10 ? 2 : 1
            start = at
          } else {
            at += 1
          }
        }
        if (start > 0) held = held.slice(start)
        scanned = at - start
        controller.enqueue(chunk)
      },
      flush() {
        held += decoder.decode()
        // What is left holds no line ending, bar a final `\r`.
        if (held !== '') read(held.endsWith('\r') ? held.slice(0, -1) : held)
        dispatch()
      }
    })
  )
  return new Response(body, { status: answered.status, statusText: answered.statusText, headers: answered.headers })
}

/**
 * A whole Gemini answer to a request that did not stream (`generateContent`), read from a copy and passed on
 * as it came (#286). An answer that cannot be read leaves no mark, and a call with no mark is refused.
 */
async function readWholeCalls(answered: Response, marks: LostNumbers, run: AbortSignal): Promise<Response> {
  const text = await withAbort(() => answered.clone().text(), run).catch((cause: unknown) => {
    if (isCancelled(cause)) throw cause
    return ''
  })
  try {
    marks.answer(JSON.parse(text), false)
  } catch {
    // Not JSON: the SDK reads it as it is, and makes no call from it.
  }
  return answered
}

/** The reasoning member that is not the pinned one. */
const otherField = (field: ReasoningField): ReasoningField => (field === 'reasoning' ? 'reasoning_content' : 'reasoning')

/**
 * One OpenAI-compatible answer or chunk with only the pinned reasoning member
 * left on each choice's `message` or `delta` (agent#4), so the SDK, which reads
 * `reasoning_content` and then `reasoning`, reads the member the endpoint's
 * record names and no other: an empty `reasoning_content` beside the real
 * `reasoning`, for one, no longer hides it.
 */
function unpin(payload: unknown, holder: 'message' | 'delta', field: ReasoningField): void {
  const choices = (payload as { choices?: unknown } | null)?.choices
  if (!Array.isArray(choices)) return
  for (const choice of choices) {
    const held = (choice as Record<string, unknown> | null)?.[holder]
    if (held !== null && typeof held === 'object') delete (held as Record<string, unknown>)[otherField(field)]
  }
}

/** A streamed answer, its `data:` chunks re-read with only the pinned reasoning member left. */
function pinnedStream(answered: Response, field: ReasoningField): Response {
  if (answered.body === null) return answered
  const decoder = new TextDecoder()
  const encoder = new TextEncoder()
  let buffered = ''
  const rewrite = (line: string): string => {
    if (!line.startsWith('data:')) return line
    const data = line.slice(5).trim()
    if (data === '' || data === '[DONE]') return line
    try {
      const chunk: unknown = JSON.parse(data)
      unpin(chunk, 'delta', field)
      return `data: ${JSON.stringify(chunk)}`
    } catch {
      return line
    }
  }
  const body = answered.body.pipeThrough(
    new TransformStream<Uint8Array, Uint8Array>({
      transform(chunk, controller) {
        buffered += decoder.decode(chunk, { stream: true })
        const lines = buffered.split('\n')
        buffered = lines.pop()!
        if (lines.length > 0) controller.enqueue(encoder.encode(lines.map(rewrite).join('\n') + '\n'))
      },
      flush(controller) {
        buffered += decoder.decode()
        if (buffered !== '') controller.enqueue(encoder.encode(rewrite(buffered)))
      }
    })
  )
  return new Response(body, { status: answered.status, statusText: answered.statusText, headers: answered.headers })
}

/** The request with the reasoning the SDK carries back as `reasoning_content` carried under the pinned member. */
function carriedAs(body: string, field: ReasoningField): string {
  let payload: { messages?: Record<string, unknown>[] }
  try {
    payload = JSON.parse(body) as typeof payload
  } catch {
    return body
  }
  let changed = false
  for (const message of payload.messages ?? []) {
    if (message?.role !== 'assistant' || message.reasoning_content === undefined) continue
    message[field] = message.reasoning_content
    delete message.reasoning_content
    changed = true
  }
  return changed ? JSON.stringify(payload) : body
}

/**
 * A streamed request asked for a whole answer instead (agent#4), for an endpoint
 * whose record says it answers whole whatever it is asked: `stream` false and no
 * `stream_options` in the body, or the Gemini wire's whole-answer method.
 */
function askedWhole(family: EndpointKind, suffix: string, body: string): { suffix: string; body: string } {
  if (family === 'gemini') return { suffix: suffix.replace(/:streamGenerateContent(\?alt=sse)?$/, ':generateContent'), body }
  try {
    const payload = JSON.parse(body) as Record<string, unknown>
    payload.stream = false
    delete payload.stream_options
    return { suffix, body: JSON.stringify(payload) }
  } catch {
    return { suffix, body }
  }
}

/**
 * Whether the request the SDK composed asked the endpoint to stream.
 *
 * **Two wires say so in the body and one says so in the address.** The native
 * Gemini wire has no `stream` member at all: `:streamGenerateContent` against
 * `:generateContent` *is* the request, so reading the body there would answer
 * "no" to every streamed call and the re-framing would never run on the one
 * family whose SDK provider only ever streams.
 */
function asksToStream(family: EndpointKind, suffix: string, body: string): boolean {
  if (family === 'gemini') return suffix.includes(':streamGenerateContent')
  try {
    return (JSON.parse(body) as { stream?: unknown }).stream === true
  } catch {
    return false
  }
}
