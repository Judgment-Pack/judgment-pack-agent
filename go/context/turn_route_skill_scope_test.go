package runcontext

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

type skillScopeFixture struct {
	Marker  string `json:"marker"`
	Refusal struct {
		Asked string `json:"asked"`
		Text  string `json:"text"`
	} `json:"refusal"`
	Cases []struct {
		ID     string `json:"id"`
		Policy struct {
			SkillScope *string `json:"skillScope"`
		} `json:"policy"`
		Route struct {
			DecidedBy string   `json:"decidedBy"`
			Widened   bool     `json:"widened"`
			Skills    []string `json:"skills"`
		} `json:"route"`
		AskUser bool         `json:"askUser"`
		Skills  []RouteSkill `json:"skills"`
		Expect  struct {
			Scoped  bool            `json:"scoped"`
			IDs     []string        `json:"ids"`
			Loaders bool            `json:"loaders"`
			Section *string         `json:"section"`
			Outside map[string]bool `json:"outside"`
		} `json:"expect"`
	} `json:"cases"`
}

func readSkillScopeFixture(t *testing.T) skillScopeFixture {
	t.Helper()
	raw, err := os.ReadFile("../../contract/fixtures/turn-route/skill-scope.json")
	if err != nil {
		t.Fatal(err)
	}
	var v skillScopeFixture
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The shared handwritten rows (#447): which skills a turn's catalogue lists, the catalogue text, whether the
// loaders are offered and which loads are outside the route; TypeScript reads the same file.
func TestRouteSkillScopeFixtureRows(t *testing.T) {
	v := readSkillScopeFixture(t)
	declared, err := DeclareSkills(vectorSkills(t), skillHostTools, Defaults, nil, skillHostTaxonomies)
	if err != nil {
		t.Fatal(err)
	}
	idOf := map[string]string{}
	for _, s := range declared.Skills {
		idOf[s.Name] = s.ID
	}
	if got := SkillOutsideRouteText(v.Refusal.Asked); got != v.Refusal.Text {
		t.Fatalf("the refusal was %q", got)
	}
	for _, row := range v.Cases {
		t.Run(row.ID, func(t *testing.T) {
			policy := RoutingPolicy{Mode: "rules", Tiers: []string{"low"}, SkillScope: row.Policy.SkillScope}
			if !ValidRoutingPolicy(policy) {
				t.Fatal("policy refused")
			}
			route := TurnRoute{DecidedBy: row.Route.DecidedBy, Widened: row.Route.Widened, RouteSelection: RouteSelection{Skills: row.Route.Skills}}
			ids, scoped := ScopedRouteSkills(policy, route, row.Skills, row.AskUser)
			if scoped != row.Expect.Scoped || !slices.Equal(ids, row.Expect.IDs) {
				t.Fatalf("scoped %v, ids %v", scoped, ids)
			}
			if loaders := !scoped || len(ids) > 0; loaders != row.Expect.Loaders {
				t.Fatalf("loaders %v", loaders)
			}
			for name, want := range row.Expect.Outside {
				if outside := scoped && !slices.Contains(ids, idOf[name]); outside != want {
					t.Fatalf("%s outside %v", name, outside)
				}
			}
			if row.Expect.Section != nil {
				var listed []AdmittedSkill
				for _, s := range declared.Skills {
					if slices.Contains(ids, s.ID) {
						listed = append(listed, s)
					}
				}
				if section, _, _ := CatalogueSkills(listed, Defaults, v.Marker); section != *row.Expect.Section {
					t.Fatalf("the section was %q", section)
				}
			}
		})
	}
}

func TestRoutingPolicySkillScopeValues(t *testing.T) {
	for _, tc := range []struct {
		value string
		ok    bool
	}{{"run", true}, {"route", true}, {"", false}, {"Route", false}, {"routes", false}} {
		scope := tc.value
		if got := ValidRoutingPolicy(RoutingPolicy{Mode: "rules", Tiers: []string{"low"}, SkillScope: &scope}); got != tc.ok {
			t.Fatalf("%q valid %v", tc.value, got)
		}
	}
	if !ValidRoutingPolicy(RoutingPolicy{Mode: "rules", Tiers: []string{"low"}}) {
		t.Fatal("an absent skillScope is refused")
	}
	if _, err := ReadRoutingPolicy(map[string]any{"mode": "rules", "tiers": []string{"low"}, "skillScope": 1}); err == nil {
		t.Fatal("a skillScope that is not a string was read")
	}
}

func scopedSkills(t *testing.T) (Skill, Skill) {
	t.Helper()
	listed := vectorSkills(t)[1]
	other := Skill{ID: "other-style", Name: "other_style", Description: "Write release notes.", Instructions: "Lead with what changed.", Source: SkillSource{Kind: "custom", ID: "policies", Trust: "person", Version: "1"}}
	other.PinnedDigest = SkillDigest(other, skillHostTaxonomies)
	return listed, other
}

// scopedSession opens a run whose policy has the given skillScope and whose route, host-selected unless
// selected is nil, lists the given skill ids. A given store and resume continue a run on it.
func scopedSession(t *testing.T, id string, scope *string, selected []string, continued ...any) (*SessionContext, error) {
	t.Helper()
	listed, other := scopedSkills(t)
	tier := "low"
	routing := map[string]any{"mode": "rules", "tiers": []string{"low"}}
	if scope != nil {
		routing["skillScope"] = *scope
	}
	var store RunStore = NewMemoryRunStore(MemoryRunStoreOptions{})
	resume := false
	if len(continued) == 2 {
		store, resume = continued[0].(RunStore), continued[1].(bool)
	}
	session := Session{Prompt: "Question", AllowConversation: true, Critic: "off", Agent: &AgentSession{Model: "native"}, PolicyFamilies: map[string]string{"native": "codex"}, Policy: PolicyLayer{"version": 2, "routing": routing}, Skills: []Skill{listed, other},
		Context: &Input{CurrentRequest: &CurrentRequest{Message: "Question", Input: "Fixed"}, RunStore: &DurableRunInput{Store: store, ID: id, Resume: resume}}}
	if selected != nil {
		session.Route = &RouteSelection{Route: "agent", Tier: &tier, Skills: selected, Tools: "all", Operations: "all", Planning: "withheld"}
	}
	run, err := ContextualSession(context.Background(), session)
	if err != nil {
		return nil, err
	}
	t.Cleanup(run.Context.Close)
	return run.Context, nil
}

func mustScoped(t *testing.T, id string, scope *string, selected []string) *SessionContext {
	t.Helper()
	c, err := scopedSession(t, id, scope, selected)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func loadArgs(name string) json.RawMessage {
	raw, _ := json.Marshal(map[string]string{"name": name})
	return raw
}

func TestRouteSkillScopeSession(t *testing.T) {
	ctx := context.Background()
	route, run := "route", "run"
	listed, _ := scopedSkills(t)
	t.Run("on-route load, off-route refusal, route kept", func(t *testing.T) {
		c := mustScoped(t, "scoped", &route, []string{listed.ID})
		system := c.System("guidance", "")
		if !strings.Contains(system, "- issue_style (") || strings.Contains(system, "other_style") || !strings.Contains(system, SkillsEnd) {
			t.Fatalf("the system text lists %q", system)
		}
		if !c.RouteOffers(LoadSkill) || !c.RouteOffers(UnloadSkill) {
			t.Fatal("a route that lists a skill withheld the loaders")
		}
		if !strings.Contains(c.SkillCatalogue, "other_style") {
			t.Fatal("the run's own catalogue was narrowed")
		}
		before := c.Execution.State().Skills
		if err := c.RequireRouteCapability(LoadSkill, loadArgs("other_style")); err != nil || c.RoutePending() {
			t.Fatal("an off-route load asked to widen", err)
		}
		_, err := c.Skills.LoadSkillHost().Execute(ctx, loadArgs("other_style"))
		if err == nil || !strings.Contains(err.Error(), SkillOutsideRouteText("other_style")) {
			t.Fatalf("the off-route load was answered %v", err)
		}
		c.turnRoute.mu.RLock()
		kept := !c.turnRoute.route.Widened && c.turnRoute.route.DecidedBy == "host" && c.turnRoute.pending == ""
		c.turnRoute.mu.RUnlock()
		if !kept || len(c.Execution.State().Skills) != len(before) {
			t.Fatal("the refusal widened the route or loaded the skill")
		}
		if err = c.RequireRouteCapability(LoadSkill, loadArgs("issue_style")); err != nil {
			t.Fatal("an on-route load was refused", err)
		}
		if _, err = c.Skills.LoadSkillHost().Execute(ctx, loadArgs("issue_style")); err != nil {
			t.Fatal("an on-route load failed", err)
		}
		if _, err = c.Skills.LoadSkillHost().Execute(ctx, loadArgs("undeclared")); err == nil || strings.Contains(err.Error(), SkillOutsideRoute) {
			t.Fatal("a name the run never catalogued was answered as outside the route", err)
		}
	})
	t.Run("a route with no skills offers no loaders", func(t *testing.T) {
		c := mustScoped(t, "none", &route, []string{})
		if c.RouteOffers(LoadSkill) || c.RouteOffers(UnloadSkill) {
			t.Fatal("loaders offered with no skill listed")
		}
		if strings.Contains(c.System("guidance", ""), SkillsHeader) {
			t.Fatal("a catalogue for a route with no skills")
		}
		if err := c.RequireRouteCapability(LoadSkill, loadArgs("issue_style")); err != nil || c.RoutePending() {
			t.Fatal("a load widened a route that lists no skill", err)
		}
		if _, err := c.Skills.LoadSkillHost().Execute(ctx, loadArgs("issue_style")); err == nil || !strings.Contains(err.Error(), SkillOutsideRoute) {
			t.Fatal("the load was not refused", err)
		}
	})
	t.Run("a default-decided turn keeps today's behaviour", func(t *testing.T) {
		c := mustScoped(t, "default", &route, nil)
		if c.turnRoute.route.DecidedBy != "default" || c.System("guidance", "") != SystemText("guidance", c.HostParts, "")+c.SkillCatalogue || !c.RouteOffers(LoadSkill) {
			t.Fatal("a default-decided turn was narrowed")
		}
		if err := c.RequireRouteCapability(LoadSkill, loadArgs("other_style")); err != nil || c.RoutePending() {
			t.Fatal(err)
		}
		if _, err := c.Skills.LoadSkillHost().Execute(ctx, loadArgs("other_style")); err != nil {
			t.Fatal("a default-decided turn refused a load", err)
		}
	})
	t.Run("skillScope run and an absent member list every skill and widen as before", func(t *testing.T) {
		for _, scope := range []*string{&run, nil} {
			c := mustScoped(t, "unscoped", scope, []string{listed.ID})
			if c.System("guidance", "") != SystemText("guidance", c.HostParts, "")+c.SkillCatalogue || !strings.Contains(c.SkillCatalogue, "other_style") {
				t.Fatal("the catalogue was narrowed")
			}
			if err := c.RequireRouteCapability(LoadSkill, loadArgs("other_style")); !IsRouteCapabilityNeeded(err) || !c.RoutePending() {
				t.Fatal("an off-route load no longer asks to widen", err)
			}
		}
	})
	t.Run("the setting is bound into the route's binding digest", func(t *testing.T) {
		c := mustScoped(t, "bound", &route, []string{listed.ID})
		o := c.turnRoute
		o.mu.RLock()
		stored, binding, catalogue, policy := *o.route, o.binding.(map[string]any), o.catalogue, *o.policy.SkillScope
		o.mu.RUnlock()
		if policy != "route" {
			t.Fatal("the owner holds another policy")
		}
		// The route restores under the binding it was decided under and under no other skillScope, the rest of
		// the binding unchanged: the setting is in the policy the binding holds, not only in the resolved members.
		if _, err := RestoreTurnRoute(stored, catalogue, binding); err != nil {
			t.Fatal(err)
		}
		for _, other := range []*string{nil, &run} {
			changed := map[string]any{}
			for k, v := range binding {
				changed[k] = v
			}
			p := o.policy
			p.SkillScope = other
			changed["policy"] = &p
			if _, err := RestoreTurnRoute(stored, catalogue, changed); !errors.Is(err, ErrTurnRouteIdentityChanged) {
				t.Fatalf("a route decided under skillScope route restored under %v: %v", other, err)
			}
		}
	})
	t.Run("a run continued under another setting is refused, and under the same setting is continued", func(t *testing.T) {
		for _, started := range []*string{nil, &run, &route} {
			store := NewMemoryRunStore(MemoryRunStoreOptions{})
			first, err := scopedSession(t, "continued", started, []string{listed.ID}, store, false)
			if err != nil {
				t.Fatal(err)
			}
			first.Close()
			for _, continued := range []*string{nil, &run, &route} {
				same := (started == nil) == (continued == nil) && (started == nil || *started == *continued)
				c, err := scopedSession(t, "continued", continued, []string{listed.ID}, store, true)
				if same != (err == nil) {
					t.Fatalf("continued from %v under %v: %v", started, continued, err)
				}
				if c != nil {
					c.Close()
				}
			}
		}
	})
	t.Run("the critic and the reformat run keep the whole catalogue", func(t *testing.T) {
		c := mustScoped(t, "critic", &route, []string{listed.ID})
		c.CriticReading = true
		if c.System("guidance", "") != SystemText("guidance", c.HostParts, "")+c.SkillCatalogue {
			t.Fatal("the critic's catalogue was narrowed")
		}
		c.CriticReading = false
		c.Reformatting = true
		if c.System("guidance", "") != SystemText("guidance", c.HostParts, "")+c.SkillCatalogue {
			t.Fatal("the reformat run's catalogue was narrowed")
		}
	})
	// #452: an off-route load is refused to the author alone; the critic and the reformat run are not refused it (TypeScript: turnRouteSkillScope.test.ts).
	t.Run("an off-route load is refused to the author alone", func(t *testing.T) {
		_, other := scopedSkills(t)
		c := mustScoped(t, "outside", &route, []string{listed.ID})
		off := AdmittedSkill{Skill: other}
		if !c.skillOutsideRoute(off) {
			t.Fatal("the author's off-route load was not outside")
		}
		c.CriticReading = true
		if c.skillOutsideRoute(off) {
			t.Fatal("the critic's load was refused")
		}
		c.CriticReading, c.Reformatting = false, true
		if c.skillOutsideRoute(off) {
			t.Fatal("the reformat run's load was refused")
		}
	})
}
