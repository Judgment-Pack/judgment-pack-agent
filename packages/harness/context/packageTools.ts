/** ADR-0033 (#470): the tools the package declares itself beside a host's, such as the delegation coordinator's
 * delegate_tasks and the run writer's delegate_plan_steps, which the host's tool hooks never hold. Kept by the tool's
 * identity, here, behind a package export that is null, so no host marks a tool of its own through a subpath of the
 * package; a copy the package makes carries the mark (copyTaskDelegationTool). */
const own=new WeakSet<object>()
/** Marks a tool the package declares itself, and returns it. */
export function packageTool<T extends object>(tool:T):T{own.add(tool);return tool}
/** Whether the package marked this tool, or the tool it is a copy of. */
export function packageOwned(tool:object):boolean{return own.has(tool)}
/** Carries the mark of a tool to the copy the package made of it. */
export function carryPackageTool(original:object,copy:object):void{if(own.has(original))own.add(copy)}
