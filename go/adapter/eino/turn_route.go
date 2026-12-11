package eino

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/wire"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/cloudwego/eino/schema"
)

// Uses the already-open context, existing prompt/wire assembler and canonical model call.
// The private classifier stage selects a single physical attempt below retry/failover.
func (r *runState) classifyTurnRoute(ctx context.Context, tier string, config runcontext.RouteClassifier) (runcontext.RouteClassifierRecord, error) {
	// routing.classifier.model (#456): the model the classifier's request names, on the author's connection. Absent is the
	// run's own model, with every byte of the request and of the record as before.
	model := r.run.ModelID()
	if config.Model != "" {
		model = config.Model
	}
	record := runcontext.RouteClassifierRecord{Binding: runcontext.RouteDigest(map[string]any{"provider": r.sc.Provider("author"), "model": model}), PromptDigest: runcontext.RouteDigest("not-dispatched"), Status: "refused"}
	capabilities := r.capabilities
	if config.Model != "" && config.Model != r.run.ModelID() {
		// The record is the classifier model's own (its family's reasoning wire, tiers and quirks), admitted with the
		// policy; the connection is the admitted one, so a failover taken before this turn leaves no connection the
		// model was admitted on, and the classifier is recorded unsupported, never sent to another model.
		held, ok := r.run.ClassifierCapabilities(config.Model)
		switched := r.run.HasConnection() && r.run.Connection("author") != r.run.Member("models.author.provider").Value
		if !ok || switched {
			record.Status = "unsupported"
			return record, nil
		}
		capabilities = held
		oldCapabilities, oldNative := r.capabilities, r.nativeTools
		r.capabilities, r.nativeTools = held, held.NativeToolCalls
		defer func() { r.capabilities, r.nativeTools = oldCapabilities, oldNative }()
	}
	if config.Model != "" {
		r.classifierModel = config.Model
		defer func() { r.classifierModel = "" }()
	}
	if config.Reasoning != "" {
		// routing.classifier.reasoning is this request's setting, never the author's; absent keeps the route's tier.
		tier = config.Reasoning
	}
	labels := []string{}
	for label := range config.Labels {
		labels = append(labels, label)
	}
	sort.Strings(labels)
	schemaRaw, _ := json.Marshal(map[string]any{"type": "object", "properties": map[string]any{"label": map[string]any{"type": "string", "enum": labels}}, "required": []string{"label"}, "additionalProperties": false})
	params, err := wire.Parse(schemaRaw)
	if err != nil {
		return record, err
	}
	tools := []wire.WireTool{{Name: "choose_turn_route", Description: "Choose one declared route label.", Schema: params}}
	instructions := r.sc.System(runcontext.RouteClassifierGuidance(config.Labels), "")
	shown, _ := runcontext.ParseJSON(schemaRaw)
	var current *runcontext.CurrentRequest
	if r.run.RequestContext() != nil {
		current = r.run.RequestContext().CurrentRequest
	}
	opening, err := r.sc.Opening(r.session.Prompt, instructions, shown, current)
	if err != nil {
		return record, err
	}
	slot := wire.OpenThinking(wire.ThinkingTier(tier), r.family, &capabilities.Reasoning, capabilities.Tiers, capabilities.FallbackTiers)
	oldPlacement := r.placement
	r.placement = wire.TrailingUser
	defer func() { r.placement = oldPlacement }()
	r.sc.Execution.UseConnection(r.sc.Provider("author").Connection, "classifier")
	r.sc.Execution.BeginAttempt(1)
	r.call = r.modelCall(func() string { return "work" })
	var answer wire.Answer
	step := &stepRequest{system: wire.SystemText{Head: instructions}, tools: tools, tier: slot.Members(), answered: func(value wire.Answer) { answer = value }}
	_, err = (&relayModel{run: r, model: model}).Generate(context.WithValue(ctx, stepKey{}, step), []*schema.Message{userMessage(opening...)})
	prompts := r.sc.Execution.State().Prompts
	if len(prompts) > 0 {
		record.PromptDigest = "sha256:" + prompts[len(prompts)-1].Sha256
	}
	if err != nil {
		if ctx.Err() != nil || r.sc.Persistence("classifier").Writer.Failed() {
			return record, err
		}
		r.sc.Execution.RecordCompletion(contract.ProvenanceCompletion{FinishReason: "error"}, "work")
		f := failure.Normalize(err, "model", time.Now())
		if f.Code == "configuration" {
			record.Status = "unsupported"
		}
		return record, nil
	}
	completion := completionOf(answer)
	r.sc.Execution.RecordCompletion(completion, "work")
	record.Usage = map[string]int64{}
	if completion.InputTokens != nil {
		record.Usage["inputTokens"] = *completion.InputTokens
	}
	if completion.OutputTokens != nil {
		record.Usage["outputTokens"] = *completion.OutputTokens
	}
	raw := []byte(strings.TrimSpace(answer.Text))
	if len(answer.ToolCalls) == 1 && answer.ToolCalls[0].Name == "choose_turn_route" {
		raw = []byte(answer.ToolCalls[0].Arguments)
	} else if len(answer.ToolCalls) != 0 {
		record.Status = "unknown-label"
		return record, nil
	}
	var output map[string]json.RawMessage
	var label string
	if len(raw) > 512 || json.Unmarshal(raw, &output) != nil || len(output) != 1 || json.Unmarshal(output["label"], &label) != nil {
		record.Status = "unknown-label"
		return record, nil
	}
	if _, ok := config.Labels[label]; !ok || answer.FinishReason != wire.FinishStop && answer.FinishReason != wire.FinishToolCalls {
		record.Status = "unknown-label"
		return record, nil
	}
	record.Status = "label"
	record.Label = label
	return record, nil
}
