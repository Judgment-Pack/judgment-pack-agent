package turn

import runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"

// HostSystem is HOST_SYSTEM: the persona a conversation run opens with when its host names the host
// persona (agent#412), in place of ConversationSystem. It names no product, pack or graph; the host's
// identity and rules arrive in the project instructions, and the data rule follows it as for every run.
const HostSystem = "You are the host’s assistant. Answer the person’s request using the host’s instructions and tools."

// ConversationSystemFor is the conversation run's persona text: the Desk's, or the host's where the run
// names it. The persona was admitted closed when the session opened.
func ConversationSystemFor(persona string) string {
	if persona == runcontext.PersonaHost {
		return HostSystem
	}
	return ConversationSystem
}
