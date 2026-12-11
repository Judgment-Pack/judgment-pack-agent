/**
 * A number past a double, which the AI SDK's Gemini provider turns into `null` before the harness reads
 * the call (#286).
 *
 * The provider reads a `functionCall` part's `args` with `JSON.parse` and writes them out again with
 * `JSON.stringify` as the call's input, so `{"q":1e400}` reaches the harness as `{"q":null}`: an infinity
 * writes as `null`, and nothing downstream can tell it from a `null` the model wrote. TypeScript runs
 * parsed values, so the text cannot be put back. The only cure is to refuse the call, as the `deepagents`
 * engine does for a host write it cannot record (`DurableRequestUnrecordable`).
 *
 * The harness owns the one seam the text passes: the `fetch` the provider is given (`relayFetch`). It
 * reads each Gemini frame there, before the provider does, and **marks the calls whose arguments hold a
 * number `JSON.parse` reads as an infinity**. A frame is read with `JSON.parse`, the parser the provider
 * uses, so a number is marked exactly when the provider's own read loses it, and no second lexer can
 * disagree with the first about where a number ends.
 *
 * **A mark is keyed by ordinal, because a Gemini call may carry no id.** The provider makes up an id for
 * such a call, so the reader cannot know it. What both sides know is the order: the provider emits one
 * `tool-call` per `functionCall` part, in the order the parts came, and a middleware on the model counts
 * them as they leave the provider, which is before the SDK runs any tool. The k-th call out is the k-th
 * the reader counted, and its id is what the dispatch is handed.
 *
 * **What cannot be mapped is refused, not run.** A call the reader has no mark for (a frame it could not
 * read, a call it did not count) and every call of a response that streams its arguments in pieces
 * (`partialArgs`, which the harness never asks for) are treated as marked.
 */
import type { LanguageModelMiddleware } from 'ai'

/** The calls one frame holds, in the order the provider makes them, and whether their order can be known. */
export interface FrameCalls {
  /** One entry per call the provider will make: whether its arguments hold a number that reads as an infinity. */
  calls: boolean[]
  /** The provider makes calls from this frame that this reader does not count. */
  unmapped: boolean
}

const record = (value: unknown): value is Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value)

/** Whether a parsed value holds a number `JSON.stringify` writes as `null`: an infinity, at any depth. */
export function holdsInfinity(value: unknown): boolean {
  const pending: unknown[] = [value]
  while (pending.length > 0) {
    const held = pending.pop()
    if (typeof held === 'number') {
      if (!Number.isFinite(held)) return true
    } else if (held !== null && typeof held === 'object') {
      pending.push(...Object.values(held))
    }
  }
  return false
}

/**
 * The calls one Gemini answer, or one streamed frame of it, makes the provider emit, in order.
 *
 * Only the first candidate is read, as the provider reads only it. `streaming` is which of the
 * provider's two readers takes the frame: a streamed one makes a call from a part with a name and
 * arguments that are complete, and from a part with a name and no arguments (as `{}`); a whole answer
 * makes one from every part with a name. A part that streams its arguments in pieces is not counted
 * (the call it builds comes out when it ends), so the frame is `unmapped`, as is a frame the provider
 * reads as a refused prompt, which makes nothing.
 */
export function callsIn(frame: unknown, streaming: boolean): FrameCalls {
  const found: FrameCalls = { calls: [], unmapped: false }
  if (!record(frame)) return found
  if (streaming && record(frame.promptFeedback) && frame.promptFeedback.blockReason != null) found.unmapped = true
  const candidate = Array.isArray(frame.candidates) ? frame.candidates[0] : undefined
  const content = record(candidate) ? candidate.content : undefined
  const parts = record(content) && Array.isArray(content.parts) ? content.parts : []
  for (const part of parts) {
    const call = record(part) ? part.functionCall : undefined
    if (!record(call)) continue
    if (streaming && (call.partialArgs != null || (call.name != null && call.willContinue === true))) {
      found.unmapped = true
      continue
    }
    // A part with no name makes no call: it ends one that streamed in pieces, which is `unmapped` already.
    if (call.name == null) continue
    found.calls.push(call.args != null && holdsInfinity(call.args))
  }
  return found
}

/** What the reader found in the response being read, and what the provider has emitted of it so far. */
export interface LostNumbers {
  /** A response is about to be read: everything of the one before it is dropped. */
  begin(): void
  /** One streamed frame, as the text of its `data:` line. A frame that is not JSON adds nothing. */
  frame(text: string): void
  /** A whole answer, parsed. */
  answer(answer: unknown, streaming: boolean): void
  /** The provider emitted its next call: the k-th out is the k-th counted. */
  called(toolCallId: string): void
  /** Whether the call with this id holds a number that was lost, or could not be told. */
  refused(toolCallId: string): boolean
}

export function lostNumbers(): LostNumbers {
  let calls: boolean[] = []
  let unmapped = false
  let emitted = 0
  let refused = new Set<string>()
  const add = (found: FrameCalls) => {
    calls.push(...found.calls)
    if (found.unmapped) unmapped = true
  }
  return {
    begin() {
      calls = []
      unmapped = false
      emitted = 0
      refused = new Set()
    },
    frame(text) {
      let parsed: unknown
      try {
        parsed = JSON.parse(text)
      } catch {
        return
      }
      add(callsIn(parsed, true))
    },
    answer(answer, streaming) {
      add(callsIn(answer, streaming))
    },
    called(toolCallId) {
      // Only a mark that says `false` lets a call through: a call with no mark is one this reader did not see.
      const verdict = calls[emitted]
      emitted += 1
      if (unmapped || verdict !== false) refused.add(toolCallId)
    },
    refused: (toolCallId) => refused.has(toolCallId)
  }
}

/**
 * The middleware that counts the calls the provider emits, so a mark is carried to the id the dispatch
 * is handed. A call the provider ran itself (a code execution or a server tool) is not a `functionCall`
 * part and is not counted.
 */
export function lostNumberMiddleware(marks: LostNumbers): LanguageModelMiddleware {
  const counted = (part: { type: string; toolCallId?: string; providerExecuted?: boolean }) => {
    if (part.type === 'tool-call' && part.providerExecuted !== true && part.toolCallId !== undefined) marks.called(part.toolCallId)
  }
  return {
    specificationVersion: 'v4',
    wrapGenerate: async ({ doGenerate }) => {
      const result = await doGenerate()
      for (const part of result.content) counted(part)
      return result
    },
    wrapStream: async ({ doStream }) => {
      const { stream, ...rest } = await doStream()
      return {
        ...rest,
        stream: stream.pipeThrough(
          new TransformStream({
            transform(part, controller) {
              counted(part)
              controller.enqueue(part)
            }
          })
        )
      }
    }
  }
}
