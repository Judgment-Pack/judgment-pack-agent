package eino

import (
	"context"
	"net/http"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

// agent#456: after an author failover taken before the classifier runs, a model admitted on the author connection has
// no connection to run on: the classifier is not sent (recorded unsupported); the connection's own model is not
// affected, as with the member unset.
func TestClassifierTargetAfterAuthorFailover(t *testing.T) {
	small := &contract.CapabilityEndpointCapabilities{Tiers: &contract.CapabilityEndpointCapabilitiesTiers{Low: "small-low", Medium: "small-medium", High: "small-high"}}
	call := func(connection *string) *adapter.Run {
		return &adapter.Run{
			ModelName: "alt-model", Wire: "openai-compatible", Context: &runcontext.Input{Connection: "alt"},
			Model:             func(_ context.Context, _ string, _ relay.Request) (*http.Response, error) { return nil, nil },
			Connection:        func(string) string { return *connection },
			ModelCapabilities: map[string]map[string]*contract.CapabilityEndpointCapabilities{"alt": {"small": small}},
		}
	}
	members := runcontext.PolicyMembers{"models.author.provider": {Value: "alt"}}
	for _, item := range []struct {
		note, connection, model   string
		other, usable, resolvable bool
	}{
		{"admitted connection, another model", "alt", "small", true, true, true},
		{"after a failover, another model", "backup", "small", true, false, true},
		{"after a failover, the connection's own model", "backup", "alt-model", false, true, true},
		{"no record for the model", "alt", "ghost", true, false, false},
		{"unset", "backup", "", false, true, false},
	} {
		connection := item.connection
		session := adapter.NewRequestSession(call(&connection), members)
		held, other, usable := classifierTarget(session, item.model)
		if other != item.other || usable != item.usable || item.resolvable && item.other && held.Tiers["medium"] != "small-medium" {
			t.Fatalf("%s: other %v, usable %v, tiers %+v", item.note, other, usable, held.Tiers)
		}
	}
}
