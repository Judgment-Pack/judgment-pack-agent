package runcontext

// ChildTimeLimitMember is the resolved policy member that selects what a delegated child's time limit does in a
// task-steps run (ADR-0032). It has no default in the table: a host that does not set it gets no member in any
// record, and the behaviour is the one the unset member names, ChildTimeLimitTaskFails.
const ChildTimeLimitMember = "delegation.childTimeLimit"

const (
	// ChildTimeLimitTaskFails: the child's task fails with a time-limit reason and the parent carries on.
	ChildTimeLimitTaskFails = "task-fails"
	// ChildTimeLimitRunStops: the whole run stops, with one error that names the time limit.
	ChildTimeLimitRunStops = "run-stops"
)

// ChildTimeLimitStopsRun is whether the resolved policy holds `delegation.childTimeLimit: run-stops`. Every other
// state, the member unset included, is task-fails.
func ChildTimeLimitStopsRun(members PolicyMembers) bool {
	value, _ := members[ChildTimeLimitMember].Value.(string)
	return value == ChildTimeLimitRunStops
}
