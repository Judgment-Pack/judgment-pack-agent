import {AIFailureError,authoredFailure,failure} from './failures'
import type {ModelCall} from './engine'

/**
 * ADR-0032: what a delegated child's time limit does in a task-steps run, and what the limit counts. The child's limit is
 * its provider time only: the time a model request is in flight (sent, and its answer read), or an agent invocation's,
 * less the host work the invocation waits on (a durable commit, a tool call). No deadline is put on the child's own run,
 * so the limit never cuts a durable write of the child's. Go reads the same clock (`go/adapter/delegate/time_limit.go`).
 */

/** Where a child's time limit reads the time and sets its timer. A host gives none and the system's is used; a test gives one it moves by hand. */
export interface DelegationClock {
  now(): number
  /** Calls `run` once after `ms`, unless the returned stop is called first. */
  after(ms: number, run: () => void): () => void
}
export const systemClock: DelegationClock = {now: () => Date.now(), after: (ms, run) => { const timer = setTimeout(run, ms); return () => clearTimeout(timer) }}

/** The resolved policy member that selects what a spent limit does; absent means `task-fails`. */
export const CHILD_TIME_LIMIT_MEMBER = 'delegation.childTimeLimit'
/** The reason a task that spent its time limit carries, and the detail of the failure that names it. */
export const TIME_LIMIT = 'The task reached its time limit. No automatic retry was made.'
/** Whether the resolved policy holds `delegation.childTimeLimit: run-stops`; every other state, the member unset included, is `task-fails`. */
export const childTimeLimitStopsRun = (members: Record<string, {value?: unknown}> | undefined): boolean => members?.[CHILD_TIME_LIMIT_MEMBER]?.value === 'run-stops'

/** What a provider call fails with when the limit is spent under it (run-stops): the one failure the run reports. */
export const timeLimitError = (): AIFailureError => authoredFailure('timeout', TIME_LIMIT, 'desk')
/** A request refused before it is sent because the child's provider time is spent: nothing was dispatched, so the run is not closed by it. */
export const timeLimitRefusal = (): AIFailureError => new AIFailureError({...failure('timeout', 'desk', 'not-started'), detail: TIME_LIMIT})

/**
 * A child's time limit in a task-steps run. Once the limit is spent no further request is sent (`exhausted`: the child's
 * task fails, refused before dispatch, and the parent carries on). Where the policy says run-stops (`preempt`) the limit
 * also aborts the request in flight, whose outcome is then unknown, and the run closes with that one time-limit failure;
 * under the default a request already sent is never abandoned, because an abandoned request is an unknown outcome and an
 * unknown outcome closes the run.
 */
export class LimitClock {
  /** Whether a request was refused before dispatch because the limit was spent. */
  refused = false
  /** Whether the limit was spent under a request in flight, which was aborted (run-stops). */
  spent = false
  private used = 0
  private busy = 0
  private since = 0
  private timer: (() => void) | undefined
  private aborts = new Map<number, () => void>()
  /** Open suspensions, and whether they stopped the clock: it starts again when the last ends, so overlapping host work is never counted. */
  private holds = 0
  private held = false
  private next = 0
  constructor(private readonly clock: DelegationClock, readonly limit: number, readonly preempt: boolean) {}

  /** Whether the child's provider time, a request in flight included, has reached its limit. */
  exhausted(): boolean {
    return this.spent || this.used + (this.busy > 0 ? this.clock.now() - this.since : 0) >= this.limit
  }
  private start() {
    if (this.busy === 0) {
      this.since = this.clock.now()
      if (this.preempt) this.timer = this.clock.after(Math.max(0, this.limit - this.used), () => this.fire())
    }
    this.busy++
  }
  private stop() {
    if (this.busy === 0) return
    this.busy--
    if (this.busy === 0) {
      this.used += this.clock.now() - this.since
      this.timer?.()
      this.timer = undefined
    }
  }
  /** The timer's: it spends the limit only if the provider time has reached it, so a timer too late to be stopped does nothing. */
  private fire() {
    if (this.spent || this.busy === 0 || this.used + this.clock.now() - this.since < this.limit) return
    this.spent = true
    for (const abort of [...this.aborts.values()]) abort()
  }
  /** Opens one provider call: the clock runs until the returned end. Where the limit preempts, `abort` is called if the limit is spent while the call is open, and at once for a call begun after it is spent. */
  begin(abort?: () => void): () => void {
    const id = this.next++
    if (this.preempt) {
      if (this.spent) { abort?.(); return () => undefined }
      if (abort) this.aborts.set(id, abort)
    }
    this.start()
    let ended = false
    return () => { if (ended) return; ended = true; this.aborts.delete(id); this.stop() }
  }
  /** Stops the clock while the caller does host work inside an open call; the returned resume ends that suspension. Suspensions nest and overlap: the clock starts again only when the last open one ends. */
  suspend(): () => void {
    if (this.busy > 0 && !this.held) { this.stop(); this.held = true }
    this.holds++
    let resumed = false
    return () => {
      if (resumed) return
      resumed = true
      this.holds--
      if (this.holds === 0 && this.held) { this.held = false; if (!this.spent) this.start() }
    }
  }
  /** `inner` with its time counted: the clock runs while a request is sent and while its answer's body is read, never between the two, where the caller does its own work (a durable commit among it). */
  call(inner: ModelCall): ModelCall {
    return async (suffix, request) => {
      const stopped = new AbortController()
      const end = this.begin(() => stopped.abort())
      let answered: Response
      try {
        answered = await inner(suffix, {...request, signal: request.signal ? AbortSignal.any([request.signal, stopped.signal]) : stopped.signal})
      } catch (error) {
        end()
        throw this.preempt && this.spent ? timeLimitError() : error
      }
      end()
      if (!answered.body) return answered
      const reader = answered.body.getReader()
      const body = new ReadableStream<Uint8Array>({
        pull: async controller => {
          const reading = this.begin(() => stopped.abort())
          try {
            const read = await reader.read()
            reading()
            if (read.done) controller.close(); else controller.enqueue(read.value)
          } catch (error) {
            reading()
            controller.error(this.preempt && this.spent ? timeLimitError() : error)
          }
        },
        cancel: reason => reader.cancel(reason)
      })
      return new Response(body, {status: answered.status, statusText: answered.statusText, headers: answered.headers})
    }
  }
}
