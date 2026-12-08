import type {EffectHost,EffectOperation,LeaseFence,ReauthorizationRequired} from './lease'
import type {RunStore} from './run'

/** #226: a resumed re-authorization wait's grant: the one never-admitted dispatch its continuation may send again. */
export interface ReauthorizedGrant {operation:EffectOperation;used:boolean}
/** What a fenced view stands for. Kept here, behind a package export that is null, so no host reads the store and fence behind a
 * view through a subpath of the package (#368); lease.ts alone fills it. */
export const leased=new WeakMap<object,{fence:LeaseFence;store:RunStore;effectHost?:EffectHost;reauthorization?:ReauthorizationRequired;grant?:ReauthorizedGrant}>()
/** The store and fence behind a fenced view; undefined for any other store. */
export function leasedViewOf(store:RunStore):{fence:LeaseFence;store:RunStore}|undefined{const lease=leased.get(store);return lease?{fence:lease.fence,store:lease.store}:undefined}
