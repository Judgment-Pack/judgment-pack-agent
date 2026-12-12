package runcontext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// #377: the per-tool descriptor digest, by the reference gateway's definition, against the gateway's
// own vectors (cited by commit and SHA-256) and the package's hand-written cases.
func TestToolDescriptorDigestGatewayVectors(t *testing.T) {
	var citation struct{ Repository, Commit, Path, Copy, Sha256 string }
	raw, err := os.ReadFile("../../contract/testdata/tool-descriptor/citation.json")
	if err != nil || json.Unmarshal(raw, &citation) != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile("../../contract/testdata/tool-descriptor/" + citation.Copy)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(copied); hex.EncodeToString(sum[:]) != citation.Sha256 || len(citation.Commit) != 40 {
		t.Fatal("gateway-v3.json is not the cited gateway file")
	}
	var v struct {
		SnapshotText    string
		DescriptorTexts map[string]string
	}
	var snapshot struct {
		Tools map[string]struct{ DescriptorDigest string }
	}
	if json.Unmarshal(copied, &v) != nil || json.Unmarshal([]byte(v.SnapshotText), &snapshot) != nil || len(v.DescriptorTexts) != 2 {
		t.Fatal("the gateway's vectors are unreadable")
	}
	for name, text := range v.DescriptorTexts {
		got, err := ToolDescriptorDigest([]byte(text), name)
		if err != nil || got != snapshot.Tools[name].DescriptorDigest {
			t.Fatalf("%s: %s, %v; the gateway names %s", name, got, err, snapshot.Tools[name].DescriptorDigest)
		}
	}
}

func TestToolDescriptorDigestCases(t *testing.T) {
	var cases struct {
		Items []struct {
			Name, Tool, Descriptor string
			Digest                 *string
		}
		Pin struct {
			Tools []struct {
				Name, Description, DescriptorDigest string
				InputSchema                         json.RawMessage
				Taxonomy                            *ToolTaxonomy
			}
			ToolListDigest string
		}
	}
	raw, err := os.ReadFile("../../contract/testdata/tool-descriptor/cases.json")
	if err != nil || json.Unmarshal(raw, &cases) != nil || len(cases.Items) != 10 {
		t.Fatal("cases.json is unreadable")
	}
	for _, c := range cases.Items {
		got, err := ToolDescriptorDigest([]byte(c.Descriptor), c.Tool)
		if c.Digest == nil && err == nil || c.Digest != nil && (err != nil || got != *c.Digest) {
			t.Fatalf("%s: %s, %v", c.Name, got, err)
		}
	}
	listed := []ListedTool{}
	for _, tool := range cases.Pin.Tools {
		listed = append(listed, ListedTool{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema, Taxonomy: tool.Taxonomy, DescriptorDigest: tool.DescriptorDigest})
	}
	if got := ToolListDigest(listed); got != cases.Pin.ToolListDigest {
		t.Fatalf("the pin %s, want %s", got, cases.Pin.ToolListDigest)
	}
}

const writeNoteDescriptor = `{"name":"write_note","inputSchema":{"type":"object"},"_meta":{"k":"v"}}`

func digestOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// descriptorNoteTool is an MCP host source's act tool declaring descriptor, under a pin that covers
// covered (none where ""), observed by served.
func descriptorNoteTool(descriptor, covered string, served *string) HostTool {
	source := ToolSource{Kind: "mcp", ID: "notes", Trust: "public"}
	if descriptor != "" {
		source.Descriptor = []byte(descriptor)
	}
	tool := HostTool{Name: "write_note", Description: "write_note", InputSchema: json.RawMessage(`{"type":"object"}`), Taxonomy: &ToolTaxonomy{Operation: "act", Effect: "act"}, Source: &source}
	source.ToolListDigest = ToolListDigest([]ListedTool{{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema, Taxonomy: tool.Taxonomy, DescriptorDigest: covered}})
	if served != nil {
		if *served == "" {
			*served = source.ToolListDigest
		}
		source.CurrentDigest = func(context.Context) (string, error) { return *served, nil }
	}
	tool.Approve = func(ApprovalRequest) string { return "allow" }
	tool.Execute = func(context.Context, json.RawMessage) (ToolResult, error) {
		return ResultOf([]Content{TextContent("done")}, nil), nil
	}
	return tool
}

// descriptorGate is delegatedGate's, at read version.
func descriptorGate(t *testing.T, port *principalPort, tool HostTool, version string) (*SourceGate, map[string]HostTool) {
	t.Helper()
	gate, byName, _ := sourceGate(t, []HostTool{tool}, Defaults, false)
	v := loadPrincipalChains(t)
	input := principalInput(v, v.Items[0], func(_ context.Context, read PrincipalAdmissionRead) ([]byte, error) {
		port.mu.Lock()
		defer port.mu.Unlock()
		port.reads = append(port.reads, read)
		return []byte(port.answer), nil
	}, func() (time.Time, error) { return time.Parse(time.RFC3339Nano, port.now) })
	input.ReadVersions = map[string]string{}
	for host := range v.Keys {
		input.ReadVersions[host] = version
	}
	input.SkillLoad = func(context.Context, PrincipalSkillLoadRead) ([]byte, error) { return []byte(`{"load":"admit"}`), nil }
	opened, err := OpenPrincipal(input)
	if err != nil {
		t.Fatal(err)
	}
	gate.UsePrincipal(opened)
	return gate, byName
}

func readBytes(port *principalPort) []string {
	port.mu.Lock()
	defer port.mu.Unlock()
	out := []string{}
	for _, read := range port.reads {
		out = append(out, CanonicalJSON(read.Value()))
	}
	return out
}

func TestADescriptorIsApprovedSentAndRefusedOnChange(t *testing.T) {
	want := digestOf(writeNoteDescriptor)
	t.Run("the approval records it, and its pin must cover it", func(t *testing.T) {
		declared, err := DeclareSources([]HostTool{descriptorNoteTool(writeNoteDescriptor, want, new(string))}, nil)
		if err != nil {
			t.Fatal(err)
		}
		entry := declared.Entries["notes__write_note"]
		if entry == nil || entry.DescriptorDigest != want {
			t.Fatalf("the approval records %+v", entry)
		}
		entry.Declared.Source.Descriptor[2] = 'N' // a host's later write to its bytes changes nothing approved
		if got := approvedVersion(entry); got == nil || *got != want {
			t.Fatalf("the approved version %v", got)
		}
		declared, err = DeclareSources([]HostTool{descriptorNoteTool(writeNoteDescriptor, "", new(string))}, nil)
		if err != nil || len(declared.Entries) != 0 || len(declared.Withheld) != 1 || !strings.Contains(declared.Withheld[0].Detail, "not the list the person approved") {
			t.Fatalf("a pin that does not cover the descriptor: %+v, %v", declared, err)
		}
	})
	t.Run("a descriptor with no observer, or not the tool's, is refused before any request", func(t *testing.T) {
		for _, tool := range []HostTool{descriptorNoteTool(writeNoteDescriptor, want, nil), descriptorNoteTool(`{"name":"read_note"}`, want, new(string)), descriptorNoteTool(` `+writeNoteDescriptor, want, new(string))} {
			if _, err := DeclareSources([]HostTool{tool}, nil); err == nil || !strings.Contains(err.Error(), "tool descriptor") {
				t.Fatalf("declared: %v", err)
			}
		}
	})
	t.Run("a version 2 read carries it; a version 1 read is the bytes it was", func(t *testing.T) {
		port := newPrincipalPort()
		gate, byName := descriptorGate(t, port, descriptorNoteTool(writeNoteDescriptor, want, new(string)), "2")
		if _, err := callThrough(gate, byName, "notes__write_note", `{}`); err != nil {
			t.Fatal(err)
		}
		reads := readBytes(port)
		if len(reads) == 0 {
			t.Fatal("no read")
		}
		for _, read := range port.reads {
			if read.ReadVersion != "2" || read.Call.Version == nil || *read.Call.Version != want {
				t.Fatalf("a version 2 read: %v", reads)
			}
		}
		one, without := newPrincipalPort(), newPrincipalPort()
		for _, run := range []struct {
			port *principalPort
			tool HostTool
		}{{one, descriptorNoteTool(writeNoteDescriptor, want, new(string))}, {without, descriptorNoteTool("", "", new(string))}} {
			gate, byName := descriptorGate(t, run.port, run.tool, "1")
			if _, err := callThrough(gate, byName, "notes__write_note", `{}`); err != nil {
				t.Fatal(err)
			}
		}
		if a, b := readBytes(one), readBytes(without); len(a) == 0 || !slices.Equal(a, b) || strings.Contains(strings.Join(a, ""), "version\"") {
			t.Fatalf("reads at \"1\" differ:\n%v\n%v", a, b)
		}
	})
	t.Run("a changed descriptor is refused before any read names the approved one", func(t *testing.T) {
		port, served := newPrincipalPort(), ""
		gate, byName := descriptorGate(t, port, descriptorNoteTool(writeNoteDescriptor, want, &served), "2")
		if _, err := callThrough(gate, byName, "notes__write_note", `{}`); err != nil {
			t.Fatal(err)
		}
		approved, before := served, len(readBytes(port))
		served = ToolListDigest([]ListedTool{{Name: "write_note", Description: "write_note", InputSchema: json.RawMessage(`{"type":"object"}`), Taxonomy: &ToolTaxonomy{Operation: "act", Effect: "act"}, DescriptorDigest: digestOf(`{"name":"write_note"}`)}})
		if _, err := callThrough(gate, byName, "notes__write_note", `{}`); err == nil {
			t.Fatal("a call after the descriptor changed ran")
		}
		served = approved
		if _, err := callThrough(gate, byName, "notes__write_note", `{}`); err == nil {
			t.Fatal("the refusal did not hold for the run")
		}
		if after := len(readBytes(port)); after != before {
			t.Fatalf("%d reads after the change", after-before)
		}
	})
	t.Run("a resume reads the recorded digest, and a changed descriptor under the old pin is withheld", func(t *testing.T) {
		resumed, err := DeclareSources([]HostTool{descriptorNoteTool(writeNoteDescriptor, want, new(string))}, nil)
		if err != nil || approvedVersion(resumed.Entries["notes__write_note"]) == nil || *approvedVersion(resumed.Entries["notes__write_note"]) != want {
			t.Fatalf("the resumed approval: %v", err)
		}
		changed := descriptorNoteTool(`{"name":"write_note","inputSchema":{"type":"object"}}`, want, new(string))
		resumed, err = DeclareSources([]HostTool{changed}, nil)
		if err != nil || len(resumed.Entries) != 0 || len(resumed.Withheld) != 1 {
			t.Fatalf("a changed descriptor under the approved pin: %+v, %v", resumed, err)
		}
	})
}
