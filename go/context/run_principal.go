package runcontext

// Agent principals and delegated authority (agent #260, ADR-0029; spec RFC 0030, a Draft): the port
// of packages/harness/principal.ts.
//
// A delegated run carries the chain of delegation statements its issuing host supplied when it
// started the run, and the package refuses, before dispatch and with a named reason, every call of a
// tool with a source that the chain does not admit. This file is the part that depends only on the
// bytes, the pinned keys and the host's answers: RFC 0030's steps 1 to 7 as the reference gateway's
// SPEC.md §11.1 reads them (VerifyPrincipalChain), the run's principal and its record member
// (OpenPrincipal), and one admission at the host's time with the host admission port's answer read
// afresh (AdmitPrincipalCall). The model never chooses, sees the bytes of, or changes the chain.
//
// RFC 0030's amendment (agent #379, the twin of #373): a link is signed with Ed25519 where it holds no
// alg and with ES256 where it holds alg "ES256", each verified only under a key pinned with that
// algorithm; and a chain's root may bind it to one scope identifier (scope.scopeId), which clause 9
// holds every link to and the request check holds every gateway call to (scope-id-mismatch).

import (
	"context"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
)

// PrincipalDelegationContext is the signing prefix of a version 1 statement.
const PrincipalDelegationContext = "judgment-pack/delegation/1:"

// The bounds of RFC 0030's open questions 3 and 21, as the reference gateway enforces them.
const (
	PrincipalMaxDepth       = 4
	PrincipalMaxLifetime    = 24 * time.Hour
	PrincipalStatementBytes = 65536
	principalMaxEntries     = 256
	principalMaxTools       = 256
	principalMaxLimits      = 16
)

// PrincipalAdmissionTimeout is how long the host's admission port may take before the call is
// refused as admission-unknown.
const PrincipalAdmissionTimeout = 5 * time.Second

// PrincipalEffects are ADR-0027's effect classes in strength order.
var PrincipalEffects = []string{"pure", "read", "read-external", "propose", "act"}

// PrincipalScopeReasons are step 11's reasons, in the order they are judged.
var PrincipalScopeReasons = []string{"source", "tool", "effect", "limit-unknown", "limit"}

// PrincipalRefusal is a named refusal (run-principal.json#/$defs/refusal); Reason is set exactly for
// out-of-scope.
type PrincipalRefusal struct {
	Name   string
	Reason string
}

// Value is the refusal as the records carry it.
func (r PrincipalRefusal) Value() *Value {
	out := ObjectOf("name", String(r.Name))
	if r.Reason != "" {
		out.Set("reason", String(r.Reason))
	}
	return out
}

// DelegationRefused is a chain or a principal the package refuses, by name. Its message repeats no
// statement and no key.
type DelegationRefused struct {
	Refusal PrincipalRefusal
	Detail  string
}

func (e *DelegationRefused) Error() string {
	text := "Delegation refused: " + e.Refusal.Name
	if e.Refusal.Reason != "" {
		text += " (" + e.Refusal.Reason + ")"
	}
	if e.Detail != "" {
		text += ": " + e.Detail
	}
	return text + "."
}

// ErrPrincipalInputInvalid is a Input.Principal the package cannot read at all.
var ErrPrincipalInputInvalid = errors.New("The run's principal is invalid.")

func principalRefuse(name, format string, args ...any) error {
	return &DelegationRefused{Refusal: PrincipalRefusal{Name: name}, Detail: fmt.Sprintf(format, args...)}
}

// PrincipalReference names a person or a service.
type PrincipalReference struct {
	Kind, Issuer, Subject string
}

// Value is the reference as the records carry it.
func (p PrincipalReference) Value() *Value {
	return ObjectOf("kind", String(p.Kind), "issuer", String(p.Issuer), "subject", String(p.Subject))
}

// PrincipalSoftware is a software identity: Package and Version, or Harness.
type PrincipalSoftware struct {
	Package, Version, Harness string
}

// Value is the identity as the records carry it.
func (s PrincipalSoftware) Value() *Value {
	if s.Harness != "" {
		return ObjectOf("harness", String(s.Harness))
	}
	return ObjectOf("package", String(s.Package), "version", String(s.Version))
}

// PrincipalAudience is the enforcing host a scope entry answers to: gateway or agent-host.
type PrincipalAudience struct {
	Kind, Name string
}

// PrincipalRecord is the record member every delegated record carries (run-principal.json).
type PrincipalRecord struct {
	Agent, Host string
	// RootActor is the root link's agent: with the subject, what a resume and a takeover must keep.
	RootActor      string
	Software       PrincipalSoftware
	Subject        PrincipalReference
	DelegationID   string
	DelegationHash string
	Chain          []string
}

// Value is the member as the records carry it.
func (r PrincipalRecord) Value() *Value {
	chain := Array()
	for _, digest := range r.Chain {
		chain.Append(String(digest))
	}
	return ObjectOf(
		"actor", ObjectOf("agent", String(r.Agent), "host", String(r.Host), "software", r.Software.Value()),
		"rootActor", String(r.RootActor),
		"subject", r.Subject.Value(),
		"delegation", ObjectOf("id", String(r.DelegationID), "digest", String(r.DelegationHash)),
		"chain", chain,
	)
}

// PrincipalSkill is one loaded skill a version "2" read names: its id and the digest it was loaded at.
type PrincipalSkill struct{ ID, Digest string }

// PrincipalSkills is a run's loaded set at the instant of a read (checkpoint.skills), taken under its
// skill gate's lock; nil is none loaded.
type PrincipalSkills func() []PrincipalSkill

// PrincipalAdmissionCall is the call an admission read names. Version and Skills are written at read
// version "2" only (ADR-0030): the descriptor digest the approval records (nil is null) and the loaded set.
type PrincipalAdmissionCall struct {
	Source, Tool, Effect string
	Count                bool
	Version              *string
	Skills               []PrincipalSkill
}

// PrincipalAdmissionRead is what the host's admission port is handed
// (run-principal.json#/$defs/admissionRead, and admissionReadV2 where ReadVersion is "2").
type PrincipalAdmissionRead struct {
	// ReadVersion is the read's version: "" and "1" are version "1", byte for byte as before it.
	ReadVersion string
	Host        string
	Audience    PrincipalAudience
	Chain       []string
	Call        PrincipalAdmissionCall
	At          string
}

func principalDigests(digests []string) *Value {
	chain := Array()
	for _, digest := range digests {
		chain.Append(String(digest))
	}
	return chain
}

// principalSkillsValue is a set of loaded skills as a version "2" read names it: ordered by id by code
// point (byte order of UTF-8), [] where none is loaded, never null.
func principalSkillsValue(skills []PrincipalSkill) *Value {
	held := slices.Clone(skills)
	slices.SortFunc(held, func(a, b PrincipalSkill) int { return strings.Compare(a.ID, b.ID) })
	out := Array()
	for _, skill := range held {
		out.Append(ObjectOf("digest", String(skill.Digest), "id", String(skill.ID)))
	}
	return out
}

// Value is the read as JSON, its members in canonical order.
func (r PrincipalAdmissionRead) Value() *Value {
	call := ObjectOf("count", Bool(r.Call.Count), "effect", String(r.Call.Effect), "source", String(r.Call.Source), "tool", String(r.Call.Tool))
	version := "1"
	if r.ReadVersion == "2" {
		version = "2"
		digest := Null()
		if r.Call.Version != nil {
			digest = String(*r.Call.Version)
		}
		call = ObjectOf("count", Bool(r.Call.Count), "effect", String(r.Call.Effect), "skills", principalSkillsValue(r.Call.Skills), "source", String(r.Call.Source), "tool", String(r.Call.Tool), "version", digest)
	}
	return ObjectOf(
		"at", String(r.At),
		"audience", ObjectOf("kind", String(r.Audience.Kind), "name", String(r.Audience.Name)),
		"call", call,
		"chain", principalDigests(r.Chain),
		"host", String(r.Host),
		"readVersion", String(version),
	)
}

// PrincipalSkillLoadRead is what the host's skill-load port is handed before a skill loads into a
// delegated run at read version "2" (run-principal.json#/$defs/skillLoadRead): the skill to load and the
// set already loaded, which never holds it.
type PrincipalSkillLoadRead struct {
	Host     string
	Audience PrincipalAudience
	Chain    []string
	Skill    PrincipalSkill
	Skills   []PrincipalSkill
	At       string
}

// Value is the read as JSON, its members in canonical order.
func (r PrincipalSkillLoadRead) Value() *Value {
	return ObjectOf(
		"at", String(r.At),
		"audience", ObjectOf("kind", String(r.Audience.Kind), "name", String(r.Audience.Name)),
		"chain", principalDigests(r.Chain),
		"host", String(r.Host),
		"load", ObjectOf("skill", ObjectOf("digest", String(r.Skill.Digest), "id", String(r.Skill.ID)), "skills", principalSkillsValue(r.Skills)),
		"readVersion", String("2"),
	)
}

// PrincipalSkillLoadPort answers one skill-load read from the issuing host's state, read afresh: its
// answer is the JSON of {"load": "admit"}, {"load": "refuse", "refusal": R}, {"refusal":
// "read-version-unsupported"} or {"refusal": "read-malformed"}. An error, another form, or no answer
// within PrincipalAdmissionTimeout refuses the load as admission-unknown.
type PrincipalSkillLoadPort func(ctx context.Context, read PrincipalSkillLoadRead) ([]byte, error)

// PrincipalAdmissionPort answers one admission read from the issuing host's state, read afresh:
// its answer is the JSON of {"admission": "admit"}, {"admission": "refuse", "refusal": R} or
// {"admission": "refuse", "refusal": "out-of-scope", "reason": X}. An error, another form, or no
// answer within PrincipalAdmissionTimeout refuses the call as admission-unknown.
type PrincipalAdmissionPort func(ctx context.Context, read PrincipalAdmissionRead) ([]byte, error)

// RunPrincipal is what the host supplies for a delegated run (Input.Principal): the chain's JSON
// text, root first; the issuing hosts' pinned Ed25519 public keys (64 lowercase hexadecimal
// characters) by host, and their keys pinned with an algorithm (Pins); the software the host states the run runs; the flat token this host
// declares for the host sources it serves; the admission port; and the host's authoritative time
// (the system clock where nil).
type RunPrincipal struct {
	Chain []byte
	Keys  map[string][]string
	// Pins are the issuing hosts' keys pinned with their algorithm, in the gateway's pin form, keyed by
	// host as Keys is (RFC 0030 §2, Signing with a P-256 key): Alg "ES256" and Key a P-256 key's
	// compressed point, 66 lowercase hexadecimal characters. A host's keys are those of both members, 1
	// to 16 in all. The algorithm is the pin's, never read from a key's length or form: a key in Keys is
	// an Ed25519 key, and a pin of another Alg is refused. Nil pins none, as before.
	Pins      map[string][]PrincipalKeyPin
	Software  PrincipalSoftware
	Audience  string
	Admission PrincipalAdmissionPort
	Clock     func() (time.Time, error)
	// Child asks the issuing host for the narrowed link of a delegated child (RFC 0030 §3); with
	// none, a delegated run starts no child.
	Child PrincipalChildPort
	// ReadVersions is the admission read version this host sends each issuing host, "1" or "2" (RFC 0030
	// §2a, ADR-0030), keyed as Keys is: a host it does not name, and a nil map, is "1". It is configured,
	// never negotiated, and a run reads it once, at start, from its root's host.
	ReadVersions map[string]string
	// SkillLoad answers the skill-load read of a run at "2"; such a run that catalogues a skill needs it.
	SkillLoad PrincipalSkillLoadPort
}

// PrincipalChildTool is one tool with a source a delegated child is offered.
type PrincipalChildTool struct{ Source, Tool string }

// PrincipalChildRequest is what the host's child port is asked for one delegated child
// (run-principal.json#/$defs/childLinkRequest).
type PrincipalChildRequest struct {
	Host          string
	Chain         []string
	Task, Profile string
	Tools         []PrincipalChildTool
}

// Value is the request as JSON, its members in canonical order.
func (r PrincipalChildRequest) Value() *Value {
	chain, tools := Array(), Array()
	for _, digest := range r.Chain {
		chain.Append(String(digest))
	}
	for _, tool := range r.Tools {
		tools.Append(ObjectOf("source", String(tool.Source), "tool", String(tool.Tool)))
	}
	return ObjectOf("chain", chain, "host", String(r.Host), "profile", String(r.Profile), "readVersion", String("1"), "task", String(r.Task), "tools", tools)
}

// PrincipalChildPort answers one child request: the JSON of {"chain": text} (the child's whole chain,
// the parent's and the link issued below it) or {"refusal": R}. An error, another form, or no answer
// within PrincipalAdmissionTimeout refuses the child as admission-unknown.
type PrincipalChildPort func(ctx context.Context, request PrincipalChildRequest) ([]byte, error)

// PrincipalBinding is what a lease and a wait hold of a delegated run's principals, in the form of the
// gateway's reservation scope (run-principal.json#/$defs/binding): a takeover or a resume keeps them.
type PrincipalBinding = contract.RunPrincipalBinding

// Binding is the binding of a principal record.
func (r PrincipalRecord) Binding() *PrincipalBinding {
	return &PrincipalBinding{Sub: contract.RunPrincipalPrincipalReference{Kind: r.Subject.Kind, Issuer: r.Subject.Issuer, Subject: r.Subject.Subject}, RootActor: r.RootActor, Host: r.Host}
}

// ValidPrincipalBinding reports a binding of its exact form.
func ValidPrincipalBinding(b PrincipalBinding) bool {
	return (b.Sub.Kind == "person" || b.Sub.Kind == "service") && b.Sub.Issuer != "" && b.Sub.Subject != "" && principalOpaque.MatchString(b.RootActor) && PrincipalFlatToken(b.Host)
}

// SamePrincipalBinding: two bindings, or their absences, are the same principals when every member is equal.
func SamePrincipalBinding(a, b *PrincipalBinding) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func clonePrincipalBinding(b *PrincipalBinding) *PrincipalBinding {
	if b == nil {
		return nil
	}
	copied := *b
	return &copied
}

// readPrincipalBinding reads a binding of its exact form.
func readPrincipalBinding(raw []byte) (*PrincipalBinding, error) {
	var out PrincipalBinding
	if err := json.Unmarshal(raw, &out); err != nil || !ValidPrincipalBinding(out) {
		return nil, ErrPrincipalInputInvalid
	}
	return &out, nil
}

var (
	principalOpaque = regexp.MustCompile(`^[0-9a-f]{32}$`)
	principalDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	principalTime   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z$`)
	principalFlat   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	principalLimit  = regexp.MustCompile(`^x-[A-Za-z0-9._-]{1,128}$`)
	principalSig    = regexp.MustCompile(`^[0-9a-f]{128}$`)
	principalKey    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const principalTimeLayout = "2006-01-02T15:04:05.000Z"

// PrincipalFlatToken is [A-Za-z0-9._-]{1,128}, never . or ..
func PrincipalFlatToken(s string) bool { return principalFlat.MatchString(s) && s != "." && s != ".." }

func principalGatewayName(s string) bool {
	if len(s) == 0 || len(s) > 256 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func principalLimitName(s string) bool {
	return s == "calls" || principalLimit.MatchString(s) && s != "x-." && s != "x-.."
}

func principalParseTime(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok || !principalTime.MatchString(s) {
		return time.Time{}, false
	}
	t, err := time.Parse(principalTimeLayout, s)
	if err != nil || t.Format(principalTimeLayout) != s {
		return time.Time{}, false
	}
	return t, true
}

// PrincipalTime is an instant in the record form, to the millisecond.
func PrincipalTime(t time.Time) string {
	return t.UTC().Truncate(time.Millisecond).Format(principalTimeLayout)
}

// The gateway's §8.4 key rule: canonical, not of small order, on the curve.
var (
	principalP    = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
	principalL, _ = new(big.Int).SetString("7237005577332262213973186563042994240857116359379907606001950938285454250989", 10)
	principalD    = func() *big.Int {
		inv := new(big.Int).ModInverse(big.NewInt(121666), principalP)
		d := new(big.Int).Mul(new(big.Int).Sub(principalP, big.NewInt(121665)), inv)
		return d.Mod(d, principalP)
	}()
	principalSmallOrder = []string{
		"0100000000000000000000000000000000000000000000000000000000000000",
		"ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
		"0000000000000000000000000000000000000000000000000000000000000000",
		"0000000000000000000000000000000000000000000000000000000000000080",
		"26e8958fc2b227b045c3f489f2ef98f0d5dfac05d3c63339b13802886d53fc05",
		"26e8958fc2b227b045c3f489f2ef98f0d5dfac05d3c63339b13802886d53fc85",
		"c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a",
		"c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac03fa",
	}
)

func principalLittleEndian(b []byte) *big.Int {
	reversed := make([]byte, len(b))
	for i := range b {
		reversed[len(b)-1-i] = b[i]
	}
	return new(big.Int).SetBytes(reversed)
}

// PrincipalKeyProblem says why 64 hexadecimal characters are not a key a reader may pin, or "".
func PrincipalKeyProblem(key string) string {
	if !principalKey.MatchString(key) {
		return "key-malformed"
	}
	b, _ := hex.DecodeString(key)
	sign := b[31]&0x80 != 0
	low := append([]byte(nil), b...)
	low[31] &= 0x7f
	y := principalLittleEndian(low)
	pMinus1 := new(big.Int).Sub(principalP, big.NewInt(1))
	if y.Cmp(principalP) >= 0 || sign && (y.Cmp(big.NewInt(1)) == 0 || y.Cmp(pMinus1) == 0) {
		return "key-not-canonical"
	}
	if slices.Contains(principalSmallOrder, key) {
		return "key-small-order"
	}
	y2 := new(big.Int).Mul(y, y)
	u := new(big.Int).Sub(y2, big.NewInt(1))
	u.Mod(u, principalP)
	v := new(big.Int).Mul(principalD, y2)
	v.Add(v, big.NewInt(1))
	v.Mod(v, principalP)
	w := new(big.Int).Mul(u, new(big.Int).ModInverse(v, principalP))
	w.Mod(w, principalP)
	if w.Sign() != 0 {
		half := new(big.Int).Rsh(pMinus1, 1)
		if new(big.Int).Exp(w, half, principalP).Cmp(big.NewInt(1)) != 0 {
			return "key-not-on-curve"
		}
	}
	return ""
}

// PrincipalKeyID is a key's identifier: the first 32 characters of the hex SHA-256 of its bytes.
func PrincipalKeyID(key ed25519.PublicKey) string { return principalKeyID(key) }

// principalKeyID is the identifier of a key's bytes: 32 for Ed25519, the compressed point's 33 for P-256.
func principalKeyID(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:])[:32]
}

// The algorithms a statement is signed with (RFC 0030 §2): Ed25519 where a link holds no alg, ES256
// (ECDSA over P-256 with SHA-256) where it holds alg "ES256".
const (
	PrincipalAlgEd25519 = "Ed25519"
	PrincipalAlgES256   = "ES256"
)

// PrincipalKeyPin is one key pinned with its algorithm, in the gateway's pin form: Alg "ES256" and
// Key a P-256 key's compressed point (66 lowercase hexadecimal characters).
type PrincipalKeyPin struct {
	Alg string `json:"alg"`
	Key string `json:"key"`
}

// PrincipalPinnedKey is a pinned key with the algorithm it was pinned with: only a link of that
// algorithm is verified under it. Key is its bytes: 32 for Ed25519, the compressed point's 33 for ES256.
type PrincipalPinnedKey struct {
	Alg string
	Key []byte
}

// PrincipalPinnedKeys are the pinned keys, by host, by key identifier, each with its algorithm.
type PrincipalPinnedKeys map[string]map[string]PrincipalPinnedKey

// PinPrincipalKeys reads each host's Ed25519 keys: PinPrincipalKeyPins with no pins.
func PinPrincipalKeys(keys map[string][]string) (PrincipalPinnedKeys, error) {
	return PinPrincipalKeyPins(keys, nil)
}

// PinPrincipalKeyPins reads each host's keys, holding every key to its algorithm's key rule; a key
// that fails it is refused, never pinned. The algorithm is the pin's: a key in keys is an Ed25519
// key, a pin {Alg: "ES256", Key} a P-256 key. A key's length or form is held to that algorithm and
// never read as one.
func PinPrincipalKeyPins(keys map[string][]string, pins map[string][]PrincipalKeyPin) (PrincipalPinnedKeys, error) {
	if keys == nil && pins == nil {
		return nil, fmt.Errorf("%w keys names no host", ErrPrincipalInputInvalid)
	}
	hosts := map[string]bool{}
	for host := range keys {
		hosts[host] = true
	}
	for host := range pins {
		hosts[host] = true
	}
	out := PrincipalPinnedKeys{}
	for host := range hosts {
		if count := len(keys[host]) + len(pins[host]); !PrincipalFlatToken(host) || count == 0 || count > 16 {
			return nil, fmt.Errorf("%w keys names a host that is not a flat token, or a host with no keys", ErrPrincipalInputInvalid)
		}
		held := map[string]PrincipalPinnedKey{}
		hold := func(alg, key, problem string) error {
			if problem != "" {
				return fmt.Errorf("%w a pinned key is refused (%s)", ErrPrincipalInputInvalid, problem)
			}
			b, _ := hex.DecodeString(key)
			id := principalKeyID(b)
			if was, present := held[id]; present && was.Alg != alg {
				return fmt.Errorf("%w two pinned keys of a host share a key identifier", ErrPrincipalInputInvalid)
			}
			held[id] = PrincipalPinnedKey{Alg: alg, Key: b}
			return nil
		}
		for _, key := range keys[host] {
			if err := hold(PrincipalAlgEd25519, key, PrincipalKeyProblem(key)); err != nil {
				return nil, err
			}
		}
		for _, pin := range pins[host] {
			problem := "key-malformed"
			if pin.Alg == PrincipalAlgES256 {
				_, problem = PrincipalP256Point(pin.Key)
			}
			if err := hold(PrincipalAlgES256, pin.Key, problem); err != nil {
				return nil, err
			}
		}
		out[host] = held
	}
	return out, nil
}

// ES256 (RFC 0030 §2, Signing with a P-256 key; the gateway's §1.5): ECDSA over P-256 with SHA-256, cofactor 1.
var (
	principalP256P          = elliptic.P256().Params().P
	principalP256B          = elliptic.P256().Params().B
	principalP256Compressed = regexp.MustCompile(`^0[23][0-9a-f]{64}$`)
)

// PrincipalP256Point is a P-256 key's uncompressed point (04, x, y) from its compressed one, or why
// it is not a key a reader may pin: 33 bytes (66 lowercase hexadecimal characters), the first 02 (y
// even) or 03 (y odd), x below p, and x³ − 3x + b a square modulo p, so the point exists. The
// uncompressed form and every other length are refused. p ≡ 3 (mod 4), so the square root is a power.
func PrincipalP256Point(key string) ([]byte, string) {
	if !principalP256Compressed.MatchString(key) {
		return nil, "key-malformed"
	}
	b, _ := hex.DecodeString(key)
	x := new(big.Int).SetBytes(b[1:])
	if x.Cmp(principalP256P) >= 0 {
		return nil, "key-not-canonical"
	}
	rhs := new(big.Int).Mul(x, x)
	rhs.Mul(rhs, x)
	rhs.Sub(rhs, new(big.Int).Mul(big.NewInt(3), x))
	rhs.Add(rhs, principalP256B)
	rhs.Mod(rhs, principalP256P)
	root := new(big.Int).Add(principalP256P, big.NewInt(1))
	y := new(big.Int).Exp(rhs, root.Rsh(root, 2), principalP256P)
	if new(big.Int).Exp(y, big.NewInt(2), principalP256P).Cmp(rhs) != 0 {
		return nil, "key-not-on-curve"
	}
	if y.Bit(0) != uint(b[0]&1) {
		y.Sub(principalP256P, y).Mod(y, principalP256P)
	}
	point := make([]byte, 65)
	point[0] = 4
	x.FillBytes(point[1:33])
	y.FillBytes(point[33:])
	return point, ""
}

// principalVerifies is whether signature is alg's signature of message under key: only where key
// was pinned with alg. Ed25519 holds S below the group order; ES256 is r||s with 1 ≤ r ≤ n − 1 and
// 1 ≤ s ≤ (n − 1)/2 (low S, which plain ECDSA does not hold), verified over SHA-256 of message, the
// rule a gateway receipt's ES256 signature is held to (gatewayVerifies).
func principalVerifies(alg string, key PrincipalPinnedKey, signature string, message []byte) bool {
	b, err := hex.DecodeString(signature)
	if err != nil || key.Alg != alg {
		return false
	}
	switch alg {
	case PrincipalAlgEd25519:
		if len(b) != ed25519.SignatureSize || len(key.Key) != ed25519.PublicKeySize {
			return false
		}
		if principalLittleEndian(b[32:]).Cmp(principalL) >= 0 {
			return false
		}
		return ed25519.Verify(ed25519.PublicKey(key.Key), message, b)
	case PrincipalAlgES256:
		return gatewayVerifies(GatewayAlgES256, gatewayKey{alg: GatewayAlgES256, key: key.Key}, message, b)
	}
	return false
}

// PrincipalScopeIdentifier is whether s is a scope identifier in the gateway's §1.2a form, never the
// marker unscoped (RFC 0030 §2, Binding a chain to one scope identifier): 1 to 128 bytes of UTF-8,
// one line, holding no code point display policy 1 refuses (Cc, Bidi_Control,
// Default_Ignorable_Code_Point, Co, Cn, Noncharacter_Code_Point, Unicode 15.0.0). It is opaque:
// compared as written, never folded, trimmed or normalized. Cn is read from the package's own Unicode
// 15.0.0 table (a graphic code point is assigned), with the format and separator classes, whose
// members are assigned too, so a code point a later Unicode assigns is still refused.
func PrincipalScopeIdentifier(s string) bool {
	if s == "unscoped" || len(s) < 1 || len(s) > 128 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.In(r, unicode.Cc, unicode.Bidi_Control, unicode.Co, unicode.Noncharacter_Code_Point) || principalDefaultIgnorable(r) {
			return false
		}
		if !descriptorGraphic(r) && !unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return false
		}
	}
	return true
}

// principalDefaultIgnorable is Default_Ignorable_Code_Point as Unicode's DerivedCoreProperties
// derives it: Other_Default_Ignorable_Code_Point, Cf and Variation_Selector, less White_Space,
// U+FFF9..U+FFFB, U+13430..U+1343F and Prepended_Concatenation_Mark.
func principalDefaultIgnorable(r rune) bool {
	switch {
	case unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
		return true
	case !unicode.Is(unicode.Cf, r), unicode.Is(unicode.White_Space, r), r >= 0xfff9 && r <= 0xfffb, r >= 0x13430 && r <= 0x1343f, unicode.Is(unicode.Prepended_Concatenation_Mark, r):
		return false
	}
	return true
}

type principalEntry struct {
	audience PrincipalAudience
	source   string
	tools    []string
	effects  []string
	limits   map[string]int64
}

// PrincipalLink is one link as verified.
type PrincipalLink struct {
	value map[string]any
	// Alg is the signature's algorithm: ES256 where the link holds alg, Ed25519 where it holds none.
	Alg string
	// ScopeID is the scope identifier the link is bound to (scope.scopeId), or "" for an unbound link.
	ScopeID     string
	ID, Host    string
	KeyID       string
	Sub         PrincipalReference
	Agent       string
	Software    PrincipalSoftware
	entries     []principalEntry
	MayDelegate bool
	IssuedAt    time.Time
	ExpiresAt   time.Time
	ParentID    string
	ParentHash  string
	Depth       int64
	Signature   string
	Digest      string
}

// PrincipalChain is a chain that passed steps 1 to 7, root first; ScopeID the scope identifier it is
// bound to, the root's, which clause 9 holds every link to, or "" for an unbound chain.
type PrincipalChain struct {
	Links   []*PrincipalLink
	Digests []string
	ScopeID string
}

func principalOnly(v any, members ...string) (map[string]any, bool) {
	obj, ok := v.(map[string]any)
	if !ok || len(obj) != len(members) {
		return nil, false
	}
	for _, m := range members {
		if _, present := obj[m]; !present {
			return nil, false
		}
	}
	return obj, true
}

func principalReference(v any) (PrincipalReference, bool) {
	obj, ok := principalOnly(v, "kind", "issuer", "subject")
	if !ok {
		return PrincipalReference{}, false
	}
	kind, _ := obj["kind"].(string)
	issuer, ok1 := obj["issuer"].(string)
	subject, ok2 := obj["subject"].(string)
	if (kind != "person" && kind != "service") || !ok1 || !ok2 || issuer == "" || subject == "" {
		return PrincipalReference{}, false
	}
	return PrincipalReference{kind, issuer, subject}, true
}

func principalSoftware(v any) (PrincipalSoftware, bool) {
	if obj, ok := principalOnly(v, "package", "version"); ok {
		p, ok1 := obj["package"].(string)
		ver, ok2 := obj["version"].(string)
		return PrincipalSoftware{Package: p, Version: ver}, ok1 && ok2 && p != "" && ver != ""
	}
	if obj, ok := principalOnly(v, "harness"); ok {
		h, ok := obj["harness"].(string)
		return PrincipalSoftware{Harness: h}, ok && principalDigest.MatchString(h)
	}
	return PrincipalSoftware{}, false
}

func principalSorted(v any, max int) ([]string, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 || len(arr) > max {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for i, item := range arr {
		s, ok := item.(string)
		if !ok || i > 0 && out[i-1] >= s {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func principalStrength(effect string) int { return slices.Index(PrincipalEffects, effect) }

func principalParseEntry(v any) (principalEntry, bool) {
	obj, ok := principalOnly(v, "audience", "source", "tools", "effects", "limits")
	if !ok {
		return principalEntry{}, false
	}
	var e principalEntry
	audience, ok := principalOnly(obj["audience"], "kind", "name")
	if !ok {
		return principalEntry{}, false
	}
	e.audience.Kind, _ = audience["kind"].(string)
	e.audience.Name, _ = audience["name"].(string)
	switch {
	case e.audience.Kind == "gateway" && principalGatewayName(e.audience.Name):
	case e.audience.Kind == "agent-host" && PrincipalFlatToken(e.audience.Name):
	default:
		return principalEntry{}, false
	}
	if e.source, ok = obj["source"].(string); !ok || e.source == "" {
		return principalEntry{}, false
	}
	if e.tools, ok = principalSorted(obj["tools"], principalMaxTools); !ok {
		return principalEntry{}, false
	}
	effects, ok := obj["effects"].([]any)
	if !ok || len(effects) == 0 {
		return principalEntry{}, false
	}
	for i, item := range effects {
		s, ok := item.(string)
		strength := principalStrength(s)
		if !ok || strength < 0 || i > 0 && strength <= principalStrength(e.effects[i-1]) {
			return principalEntry{}, false
		}
		e.effects = append(e.effects, s)
	}
	limits, ok := obj["limits"].(map[string]any)
	if !ok || len(limits) > principalMaxLimits {
		return principalEntry{}, false
	}
	e.limits = map[string]int64{}
	for name, bound := range limits {
		n, isInt := bound.(int64)
		if !principalLimitName(name) || !isInt || n < 0 {
			return principalEntry{}, false
		}
		e.limits[name] = n
	}
	return e, true
}

func principalEntryLess(a, b principalEntry) bool {
	if a.audience.Kind != b.audience.Kind {
		return a.audience.Kind < b.audience.Kind
	}
	if a.audience.Name != b.audience.Name {
		return a.audience.Name < b.audience.Name
	}
	return a.source < b.source
}

var principalMembers = []string{"delegationVersion", "id", "host", "keyId", "sub", "act", "scope", "mayDelegate", "issuedAt", "expiresAt", "parent", "depth", "signature"}

// principalParseLink holds one link to version 1's structure (step 3).
func principalParseLink(obj map[string]any) (*PrincipalLink, string) {
	for _, m := range principalMembers {
		if _, present := obj[m]; !present {
			return nil, "member " + m + " is missing"
		}
	}
	l := &PrincipalLink{value: obj}
	var ok bool
	if l.ID, ok = obj["id"].(string); !ok || !principalOpaque.MatchString(l.ID) {
		return nil, "id is not an opaque identifier"
	}
	if l.Host, ok = obj["host"].(string); !ok || !PrincipalFlatToken(l.Host) {
		return nil, "host is not a flat token"
	}
	if l.KeyID, ok = obj["keyId"].(string); !ok || !principalOpaque.MatchString(l.KeyID) {
		return nil, "keyId is not a key identifier"
	}
	if l.Sub, ok = principalReference(obj["sub"]); !ok {
		return nil, "sub is not a principal reference"
	}
	act, ok := principalOnly(obj["act"], "agent", "software")
	if !ok {
		return nil, "act is not {agent, software}"
	}
	if l.Agent, ok = act["agent"].(string); !ok || !principalOpaque.MatchString(l.Agent) {
		return nil, "act.agent is not an opaque identifier"
	}
	if l.Software, ok = principalSoftware(act["software"]); !ok {
		return nil, "act.software is not a software identity"
	}
	l.Alg = PrincipalAlgEd25519
	if alg, present := obj["alg"]; present {
		if alg != PrincipalAlgES256 {
			return nil, `alg is not the string "ES256"`
		}
		l.Alg = PrincipalAlgES256
	}
	scope, ok := principalOnly(obj["scope"], "sources")
	if !ok {
		if scope, ok = principalOnly(obj["scope"], "sources", "scopeId"); !ok {
			return nil, "scope is not {sources} or {sources, scopeId}"
		}
		if l.ScopeID, ok = scope["scopeId"].(string); !ok || !PrincipalScopeIdentifier(l.ScopeID) {
			return nil, "scope.scopeId is not a scope identifier"
		}
	}
	sources, ok := scope["sources"].([]any)
	if !ok || len(sources) == 0 || len(sources) > principalMaxEntries {
		return nil, "scope.sources is not an array of 1 to 256 entries"
	}
	for i, sv := range sources {
		e, ok := principalParseEntry(sv)
		if !ok {
			return nil, fmt.Sprintf("scope.sources[%d] is not a scope entry", i)
		}
		if i > 0 && !principalEntryLess(l.entries[i-1], e) {
			return nil, "scope.sources is out of order or repeats an audience and source"
		}
		l.entries = append(l.entries, e)
	}
	if l.MayDelegate, ok = obj["mayDelegate"].(bool); !ok {
		return nil, "mayDelegate is not a boolean"
	}
	if l.IssuedAt, ok = principalParseTime(obj["issuedAt"]); !ok {
		return nil, "issuedAt is not a time"
	}
	if l.ExpiresAt, ok = principalParseTime(obj["expiresAt"]); !ok {
		return nil, "expiresAt is not a time"
	}
	if !l.ExpiresAt.After(l.IssuedAt) {
		return nil, "expiresAt is not after issuedAt"
	}
	if l.ExpiresAt.Sub(l.IssuedAt) > PrincipalMaxLifetime {
		return nil, "the link lives more than 24 hours"
	}
	if l.Depth, ok = obj["depth"].(int64); !ok || l.Depth < 0 {
		return nil, "depth is not a non-negative integer"
	}
	if obj["parent"] == nil {
		if l.Depth != 0 {
			return nil, "a link with no parent has a depth other than 0"
		}
	} else {
		parent, ok := principalOnly(obj["parent"], "id", "digest")
		if !ok {
			return nil, "parent is neither null nor {id, digest}"
		}
		l.ParentID, _ = parent["id"].(string)
		l.ParentHash, _ = parent["digest"].(string)
		if !principalOpaque.MatchString(l.ParentID) || !principalDigest.MatchString(l.ParentHash) {
			return nil, "parent is not of its form"
		}
		if l.Depth == 0 {
			return nil, "a link with a parent has a depth of 0"
		}
	}
	if l.Signature, ok = obj["signature"].(string); !ok || !principalSig.MatchString(l.Signature) {
		return nil, "signature is not 128 lowercase hexadecimal characters"
	}
	canonical := descriptorCanonical(obj)
	if len(canonical) > PrincipalStatementBytes {
		return nil, "the link is over 65536 bytes"
	}
	sum := sha256.Sum256([]byte(canonical))
	l.Digest = "sha256:" + hex.EncodeToString(sum[:])
	return l, ""
}

func (l *PrincipalLink) signingInput() []byte {
	covered := make(map[string]any, len(l.value))
	for name, v := range l.value {
		if name != "signature" {
			covered[name] = v
		}
	}
	return []byte(PrincipalDelegationContext + descriptorCanonical(covered))
}

// PrincipalWidening is clauses 4 to 8 for a child and its parent: why the child is wider, or "".
func PrincipalWidening(c, p *PrincipalLink) string {
	if c.Sub != p.Sub {
		return "changes the subject"
	}
	if c.IssuedAt.Before(p.IssuedAt) || c.ExpiresAt.After(p.ExpiresAt) {
		return "is valid outside its parent's validity"
	}
	for _, e := range c.entries {
		var parent *principalEntry
		for i := range p.entries {
			pe := &p.entries[i]
			if pe.audience == e.audience && pe.source == e.source {
				parent = pe
				break
			}
		}
		if parent == nil {
			return "admits a source its parent does not"
		}
		for _, t := range e.tools {
			if !slices.Contains(parent.tools, t) {
				return "admits a tool its parent does not"
			}
		}
		for _, effect := range e.effects {
			if !slices.Contains(parent.effects, effect) {
				return "admits an effect its parent does not"
			}
		}
		for name, bound := range parent.limits {
			mine, present := e.limits[name]
			if !present || mine > bound {
				return "drops or raises a limit of its parent"
			}
		}
	}
	if !p.MayDelegate {
		return "is below a link that permits no child"
	}
	// Clause 9: the binding is the root's, and each child repeats it; a bound link under an unbound one is refused too.
	if c.ScopeID != p.ScopeID {
		switch {
		case p.ScopeID == "":
			return "is bound under an unbound parent"
		case c.ScopeID == "":
			return "is unbound under a bound parent"
		}
		return "is bound to another scope identifier than its parent"
	}
	return ""
}

// VerifyPrincipalChain applies steps 1 to 7 to a chain's JSON text, in order, stopping at the first
// failure; within a step the links are taken root first. Its error is a *DelegationRefused.
func VerifyPrincipalChain(text []byte, keys PrincipalPinnedKeys) (*PrincipalChain, error) {
	// Step 1: the strict reader refuses a duplicate member and a value outside the canonical domain.
	value, err := descriptorJSON(text, true)
	if err != nil {
		return nil, principalRefuse("malformed", "the chain is not canonical-domain JSON")
	}
	arr, ok := value.([]any)
	if !ok || len(arr) == 0 || len(arr) > PrincipalMaxDepth+1 {
		return nil, principalRefuse("malformed", "a chain is an array of one to five statements")
	}
	objects := make([]map[string]any, 0, len(arr))
	for i, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, principalRefuse("malformed", "link %d is not an object", i)
		}
		if _, ok := obj["delegationVersion"].(string); !ok {
			return nil, principalRefuse("malformed", "link %d has no string delegationVersion", i)
		}
		objects = append(objects, obj)
	}
	// Step 2.
	for i, obj := range objects {
		if obj["delegationVersion"] != "1" {
			return nil, principalRefuse("unsupported-version", "link %d is of a delegation version this package does not read", i)
		}
	}
	// Step 3.
	chain := &PrincipalChain{}
	for i, obj := range objects {
		l, why := principalParseLink(obj)
		if l == nil {
			return nil, principalRefuse("malformed", "link %d: %s", i, why)
		}
		chain.Links = append(chain.Links, l)
		chain.Digests = append(chain.Digests, l.Digest)
	}
	// Step 4: the key the link names among those pinned for its host with the link's algorithm; one of
	// the other algorithm is not it.
	for i, l := range chain.Links {
		if pinned, ok := keys[l.Host][l.KeyID]; !ok || pinned.Alg != l.Alg {
			return nil, principalRefuse("key-mismatch", "link %d is signed by a key not pinned for its host with its algorithm", i)
		}
	}
	// Step 5: by the link's algorithm, which step 4 held to the pin's.
	for i, l := range chain.Links {
		if !principalVerifies(l.Alg, keys[l.Host][l.KeyID], l.Signature, l.signingInput()) {
			return nil, principalRefuse("signature-mismatch", "link %d's signature does not verify", i)
		}
	}
	// Step 6: clauses 0 to 3.
	if root := chain.Links[0]; root.ParentID != "" || root.Depth != 0 {
		return nil, principalRefuse("chain-broken", "the chain does not start at a root")
	}
	for k := 1; k < len(chain.Links); k++ {
		c, p := chain.Links[k], chain.Links[k-1]
		switch {
		case c.ParentID != p.ID || c.ParentHash != p.Digest:
			return nil, principalRefuse("chain-broken", "link %d does not name link %d as its parent", k, k-1)
		case c.Depth != p.Depth+1 || c.Depth > PrincipalMaxDepth:
			return nil, principalRefuse("chain-broken", "link %d's depth is not its parent's plus one, within the maximum", k)
		case c.Host != p.Host:
			return nil, principalRefuse("chain-broken", "link %d names another host than its parent", k)
		}
	}
	// Step 7: clauses 4 to 8.
	for k := 1; k < len(chain.Links); k++ {
		if why := PrincipalWidening(chain.Links[k], chain.Links[k-1]); why != "" {
			return nil, principalRefuse("widened", "link %d %s", k, why)
		}
	}
	chain.ScopeID = chain.Links[0].ScopeID
	return chain, nil
}

// Record is the record member of a verified chain.
func (c *PrincipalChain) Record() PrincipalRecord {
	leaf := c.Links[len(c.Links)-1]
	return PrincipalRecord{Agent: leaf.Agent, Host: leaf.Host, RootActor: c.Links[0].Agent, Software: leaf.Software, Subject: leaf.Sub, DelegationID: leaf.ID, DelegationHash: leaf.Digest, Chain: append([]string(nil), c.Digests...)}
}

// OpenedPrincipal is a delegated run's principal, opened.
type OpenedPrincipal struct {
	Chain    *PrincipalChain
	Record   PrincipalRecord
	Audience string
	Keys     PrincipalPinnedKeys
	Software PrincipalSoftware
	port     PrincipalAdmissionPort
	clock    func() (time.Time, error)
	// ReadVersion is the version of every read this run makes to its issuing host: "1" or "2".
	ReadVersion string
	skillLoad   PrincipalSkillLoadPort
	// Text is the chain's JSON text as the issuing host supplied it.
	Text []byte
	// input is the host's, which a child's principal is opened from with its own chain.
	input *RunPrincipal
}

// OpenPrincipal opens the host's Input.Principal: the input's form (ErrPrincipalInputInvalid), the
// pinned keys held to the key rule, steps 1 to 7, and the leaf's software against the software the
// host states the run runs (software-mismatch). A refusal is a *DelegationRefused.
func OpenPrincipal(input *RunPrincipal) (*OpenedPrincipal, error) {
	if input == nil {
		return nil, fmt.Errorf("%w it is absent", ErrPrincipalInputInvalid)
	}
	if !PrincipalFlatToken(input.Audience) {
		return nil, fmt.Errorf("%w audience is not a flat token", ErrPrincipalInputInvalid)
	}
	if input.Admission == nil {
		return nil, fmt.Errorf("%w admission is absent", ErrPrincipalInputInvalid)
	}
	hosts := make([]string, 0, len(input.ReadVersions))
	for host := range input.ReadVersions {
		hosts = append(hosts, host)
	}
	slices.Sort(hosts)
	for _, host := range hosts {
		if version := input.ReadVersions[host]; !PrincipalFlatToken(host) || version != "1" && version != "2" {
			return nil, fmt.Errorf("%w readVersions names %s for the issuing host %s: a read version is \"1\" or \"2\"", ErrPrincipalInputInvalid, QuoteJSON(version), QuoteJSON(host))
		}
	}
	software := input.Software
	if (software.Harness == "") == (software.Package == "" && software.Version == "") || software.Harness != "" && !principalDigest.MatchString(software.Harness) || software.Harness == "" && (software.Package == "" || software.Version == "") {
		return nil, fmt.Errorf("%w software is neither {package, version} nor {harness}", ErrPrincipalInputInvalid)
	}
	keys, err := PinPrincipalKeyPins(input.Keys, input.Pins)
	if err != nil {
		return nil, err
	}
	chain, err := VerifyPrincipalChain(input.Chain, keys)
	if err != nil {
		return nil, err
	}
	if chain.Links[len(chain.Links)-1].Software != software {
		return nil, principalRefuse("software-mismatch", "the leaf's software is not the software the host states the run runs")
	}
	clock := input.Clock
	if clock == nil {
		clock = func() (time.Time, error) { return time.Now(), nil }
	}
	version := input.ReadVersions[chain.Links[0].Host]
	if version == "" {
		version = "1"
	}
	return &OpenedPrincipal{Chain: chain, Record: chain.Record(), Audience: input.Audience, Keys: keys, Software: software, port: input.Admission, clock: clock, ReadVersion: version, skillLoad: input.SkillLoad, Text: append([]byte(nil), input.Chain...), input: input}, nil
}

// NarrowChild is the narrowed principal of a delegated child (RFC 0030 §3). A child exists only below a
// link that permits one (delegation-not-permitted, and with no child port, which issues none) and only
// with the link the issuing host issued for it (a port that gives no valid answer in time is
// admission-unknown). The model never names or supplies the link. A refusal is a *DelegationRefused.
// OpenChildPrincipal verifies what this returns.
// skills is the parent's loaded set, which its standing read names at read version "2"; the child link
// request itself stays at "1" (ADR-0030).
func NarrowChild(ctx context.Context, parent *OpenedPrincipal, task, profile string, tools []PrincipalChildTool, skills PrincipalSkills) (*RunPrincipal, error) {
	leaf := parent.Chain.Links[len(parent.Chain.Links)-1]
	if !leaf.MayDelegate {
		return nil, principalRefuse("delegation-not-permitted", "the link this run acts under permits no child")
	}
	port := parent.input.Child
	if port == nil {
		return nil, principalRefuse("delegation-not-permitted", "the host issues no child link")
	}
	// Nothing of a child starts from a delegation that no longer stands: a resumed batch has no earlier
	// check to rely on.
	standing, err := parent.AdmitPrincipalStanding(ctx, "delegate_tasks", "pure", skills)
	if err != nil {
		return nil, err
	}
	if standing != nil {
		return nil, &DelegationRefused{Refusal: *standing}
	}
	bounded, cancel := context.WithTimeout(ctx, PrincipalAdmissionTimeout)
	defer cancel()
	type answer struct {
		data []byte
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		defer func() {
			if recover() != nil {
				done <- answer{err: errors.New("child port panicked")}
			}
		}()
		data, err := port(bounded, PrincipalChildRequest{Host: leaf.Host, Chain: append([]string(nil), parent.Chain.Digests...), Task: task, Profile: profile, Tools: append([]PrincipalChildTool{}, tools...)})
		done <- answer{data, err}
	}()
	var got answer
	select {
	case got = <-done:
	case <-bounded.Done():
		got.err = bounded.Err()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	unknown := principalRefuse("admission-unknown", "the issuing host gave no child link")
	if got.err != nil {
		return nil, unknown
	}
	value, err := descriptorJSON(got.data, true)
	obj, ok := value.(map[string]any)
	if err != nil || !ok || len(obj) != 1 {
		return nil, unknown
	}
	if refusal, ok := obj["refusal"].(string); ok && (refusal == "delegation-not-permitted" || refusal == "not-parent-actor") {
		return nil, principalRefuse(refusal, "the issuing host refused the child")
	}
	chain, ok := obj["chain"].(string)
	if !ok {
		return nil, unknown
	}
	child := *parent.input
	child.Chain = []byte(chain)
	return &child, nil
}

// OpenChildPrincipal opens a child's principal under its parent's: steps 1 to 7 over the child's whole
// chain (a link wider than its parent is widened), and the chain must be the parent's with exactly one
// link below it (chain-broken): never a chain a child or a tool result supplies, and never its parent's
// whole reach under another name.
func OpenChildPrincipal(parent *OpenedPrincipal, input *RunPrincipal) (*OpenedPrincipal, error) {
	opened, err := OpenPrincipal(input)
	if err != nil {
		return nil, err
	}
	held, digests := parent.Chain.Digests, opened.Chain.Digests
	if len(digests) != len(held)+1 || !slices.Equal(digests[:len(held)], held) {
		return nil, principalRefuse("chain-broken", "the child's chain is not its parent's with one link below it")
	}
	return opened, nil
}

// PrincipalCall is the call the package admits: the audience its source answers to (nil for a
// gateway source with no mapping), its source, tool and owner-declared effect ("" where none). At read
// version "2", Version is the descriptor digest the approval of the tool records (nil where it records
// none), never the model's, the arguments' or the source's current observation, and Skills the run's
// loaded set, taken at the instant of the read.
type PrincipalCall struct {
	Audience *PrincipalAudience
	Source   string
	Tool     string
	Effect   string
	Version  *string
	Skills   PrincipalSkills
	// Gateway marks a call to a gateway source (RFC 0030 §2, Binding a chain to one scope identifier),
	// and ScopeID is the scope identifier the host's mapping fixes that source to, "" where it fixes
	// none. A host source has neither.
	Gateway bool
	ScopeID string
}

// PrincipalScopeIDRefusal is the request check of the chain's binding (RFC 0030 §2), made before
// step 8 and any admission read: a call to a gateway source is sent with the chain's scope
// identifier, or with none under an unbound chain, so a gateway source the host's mapping fixes to
// another scope identifier, to none under a bound chain, or to one under an unbound chain, is refused
// (scope-id-mismatch) before the call leaves the package. A host source is unaffected. It reads no
// issuing host, counts nothing and dispatches nothing.
func (c *PrincipalChain) PrincipalScopeIDRefusal(call PrincipalCall) *PrincipalRefusal {
	if call.Gateway && call.ScopeID != c.ScopeID {
		return &PrincipalRefusal{Name: "scope-id-mismatch"}
	}
	return nil
}

// PrincipalScopeReason is the package's own part of step 11 over every link: the first failing
// reason, within a link before the next, or "".
func (c *PrincipalChain) PrincipalScopeReason(call PrincipalCall) string {
	for _, l := range c.Links {
		var entry *principalEntry
		if call.Audience != nil {
			for i := range l.entries {
				if e := &l.entries[i]; e.audience == *call.Audience && e.source == call.Source {
					entry = e
					break
				}
			}
		}
		switch {
		case entry == nil:
			return "source"
		case call.Tool == "" || !slices.Contains(entry.tools, call.Tool):
			return "tool"
		case call.Effect == "" || !slices.Contains(entry.effects, call.Effect):
			return "effect"
		}
		for name := range entry.limits {
			if name != "calls" {
				return "limit-unknown"
			}
		}
	}
	return ""
}

var (
	principalBeforeScope = []string{"expired", "agent-unregistered", "software-mismatch", "not-issued", "revoked"}
	principalHostRefusal = []string{"expired", "agent-unregistered", "software-mismatch", "not-issued", "revoked", "subject-mismatch", "subject-unauthorized"}
	// principalStepTwelveV2 are the step 12 refusals only a version "2" call read is answered with, and
	// principalUnread the two answers to a body the issuing host does not read (RFC 0030 §2a).
	principalStepTwelveV2 = []string{"tool-version-refused", "skill-refused"}
	principalUnread       = []string{"read-version-unsupported", "read-malformed"}
	// principalSkillLoadRefusal are the refusals a skill-load read is answered with.
	principalSkillLoadRefusal = []string{"expired", "agent-unregistered", "software-mismatch", "not-issued", "revoked", "skill-refused"}
)

// principalUnreadAnswer is {"refusal": R} for R one of principalUnread, or nil.
func principalUnreadAnswer(obj map[string]any) *PrincipalRefusal {
	if name, ok := obj["refusal"].(string); ok && len(obj) == 1 && slices.Contains(principalUnread, name) {
		return &PrincipalRefusal{Name: name}
	}
	return nil
}

// principalAnswer holds the port's answer to its exact form at the read's version; ok is false where it
// is not one. A version "1" read is answered in no form version "2" adds.
func principalAnswer(data []byte, version string) (refusal *PrincipalRefusal, ok bool) {
	value, err := descriptorJSON(data, true)
	if err != nil {
		return nil, false
	}
	obj, isObject := value.(map[string]any)
	if !isObject {
		return nil, false
	}
	if version == "2" {
		if unread := principalUnreadAnswer(obj); unread != nil {
			return unread, true
		}
	}
	verdict, _ := obj["admission"].(string)
	switch {
	case verdict == "admit" && len(obj) == 1:
		return nil, true
	case verdict != "refuse":
		return nil, false
	}
	name, _ := obj["refusal"].(string)
	if name == "out-of-scope" {
		reason, _ := obj["reason"].(string)
		if len(obj) != 3 || !slices.Contains(PrincipalScopeReasons, reason) {
			return nil, false
		}
		return &PrincipalRefusal{Name: name, Reason: reason}, true
	}
	if len(obj) != 2 || !slices.Contains(principalHostRefusal, name) && !(version == "2" && slices.Contains(principalStepTwelveV2, name)) {
		return nil, false
	}
	return &PrincipalRefusal{Name: name}, true
}

// principalSkillLoadAnswer holds the skill-load port's answer to its exact form; ok is false where it is
// not one.
func principalSkillLoadAnswer(data []byte) (refusal *PrincipalRefusal, ok bool) {
	value, err := descriptorJSON(data, true)
	if err != nil {
		return nil, false
	}
	obj, isObject := value.(map[string]any)
	if !isObject {
		return nil, false
	}
	if unread := principalUnreadAnswer(obj); unread != nil {
		return unread, true
	}
	verdict, _ := obj["load"].(string)
	name, _ := obj["refusal"].(string)
	switch {
	case verdict == "admit" && len(obj) == 1:
		return nil, true
	case verdict == "refuse" && len(obj) == 2 && slices.Contains(principalSkillLoadRefusal, name):
		return &PrincipalRefusal{Name: name}, true
	}
	return nil, false
}

func (p *OpenedPrincipal) hostTime() (time.Time, bool) {
	var at time.Time
	var err error
	func() {
		defer func() {
			if recover() != nil {
				err = errors.New("clock panicked")
			}
		}()
		at, err = p.clock()
	}()
	if err != nil || at.IsZero() || at.Year() < 1970 || at.Year() > 9999 {
		return time.Time{}, false
	}
	return at.UTC().Truncate(time.Millisecond), true
}

func (p *OpenedPrincipal) askPort(ctx context.Context, read PrincipalAdmissionRead) ([]byte, error) {
	return principalAsk(ctx, func(bounded context.Context) ([]byte, error) { return p.port(bounded, read) })
}

// principalAsk asks one port, bounded by PrincipalAdmissionTimeout; a panic is an error.
func principalAsk(ctx context.Context, ask func(context.Context) ([]byte, error)) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, PrincipalAdmissionTimeout)
	defer cancel()
	type answer struct {
		data []byte
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		defer func() {
			if recover() != nil {
				done <- answer{err: errors.New("admission port panicked")}
			}
		}()
		data, err := ask(bounded)
		done <- answer{data, err}
	}()
	select {
	case got := <-done:
		return got.data, got.err
	case <-bounded.Done():
		return nil, bounded.Err()
	}
}

// AdmitPrincipalCall is one admission (RFC 0030 §2, When admission happens): at the host's time,
// step 8, the package's own part of step 11, and the port's answer for steps 9, 10, the calls
// limit and 12, read afresh. count asks the issuing host to count this dispatch: only the admission
// immediately before a dispatch this package is the enforcing host of, and only when its own checks
// held. The request check of the chain's binding (PrincipalScopeIDRefusal) is made first, before the
// host's time is read and before any read. A refusal of steps 8 to 10 the port answers, or a read that cannot be made, is reported
// before the package's own, and the package's own before the port's step 11 or 12. It returns nil
// where the call is admitted; a call whose ctx ends while it waits returns ctx's error.
func (p *OpenedPrincipal) AdmitPrincipalCall(ctx context.Context, call PrincipalCall, count bool) (*PrincipalRefusal, error) {
	if refusal := p.Chain.PrincipalScopeIDRefusal(call); refusal != nil {
		return refusal, nil
	}
	at, ok := p.hostTime()
	if !ok {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	for _, l := range p.Chain.Links {
		if at.Before(l.IssuedAt) {
			return &PrincipalRefusal{Name: "not-yet-valid"}, nil
		}
	}
	for _, l := range p.Chain.Links {
		if !at.Before(l.ExpiresAt) {
			return &PrincipalRefusal{Name: "expired"}, nil
		}
	}
	var own *PrincipalRefusal
	if reason := p.Chain.PrincipalScopeReason(call); reason != "" {
		own = &PrincipalRefusal{Name: "out-of-scope", Reason: reason}
	}
	if call.Audience == nil || principalStrength(call.Effect) < 0 || call.Tool == "" || call.Source == "" {
		if own == nil {
			own = &PrincipalRefusal{Name: "out-of-scope", Reason: "source"}
		}
		return own, nil
	}
	read := p.callRead(*call.Audience, PrincipalAdmissionCall{Source: call.Source, Tool: call.Tool, Effect: call.Effect, Count: count && own == nil, Version: call.Version}, call.Skills, at)
	data, err := p.askPort(ctx, read)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	answer, ok := principalAnswer(data, read.ReadVersion)
	switch {
	case !ok:
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	case answer != nil && (slices.Contains(principalBeforeScope, answer.Name) || slices.Contains(principalUnread, answer.Name)):
		// A body the issuing host does not read is reported where steps 8 to 10 are, and never resent.
		return answer, nil
	case own != nil:
		return own, nil
	}
	return answer, nil
}

// callRead is one call read at the run's version: at "2" the call carries the approved version and the
// loaded set, taken now, after the package's own checks and immediately before the port is asked.
func (p *OpenedPrincipal) callRead(audience PrincipalAudience, call PrincipalAdmissionCall, skills PrincipalSkills, at time.Time) PrincipalAdmissionRead {
	read := PrincipalAdmissionRead{ReadVersion: "1", Host: p.Chain.Links[0].Host, Audience: audience, Chain: append([]string(nil), p.Chain.Digests...), Call: call, At: PrincipalTime(at)}
	if p.ReadVersion != "2" {
		read.Call.Version = nil
		return read
	}
	read.ReadVersion = "2"
	read.Call.Skills = []PrincipalSkill{}
	if skills != nil {
		read.Call.Skills = append(read.Call.Skills, skills()...)
	}
	return read
}

// PrincipalRuntimeSource is the source an acting Runtime call is admitted under, as the source record
// it carries names itself. PrincipalLocalSource is the source a host tool with no source names to the
// issuing host: a scope never matches it, and its read is never counted and asks only whether the chain
// stands.
const (
	PrincipalRuntimeSource = "runtime"
	PrincipalLocalSource   = "local"
)

// AdmitPrincipalStanding is whether the chain stands, for a call a scope cannot name: a host tool with
// no source, whose reach is local by its declaration (an act or read-external tool must have a source).
// Steps 8 to 10 and 12 apply and scope does not: validity at the host's time, then the port's answer,
// read afresh, under source local with counting unset.
func (p *OpenedPrincipal) AdmitPrincipalStanding(ctx context.Context, tool, effect string, skills PrincipalSkills) (*PrincipalRefusal, error) {
	at, ok := p.hostTime()
	if !ok {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	for _, l := range p.Chain.Links {
		if at.Before(l.IssuedAt) {
			return &PrincipalRefusal{Name: "not-yet-valid"}, nil
		}
	}
	for _, l := range p.Chain.Links {
		if !at.Before(l.ExpiresAt) {
			return &PrincipalRefusal{Name: "expired"}, nil
		}
	}
	if principalStrength(effect) < 0 {
		return &PrincipalRefusal{Name: "out-of-scope", Reason: "effect"}, nil
	}
	read := p.callRead(PrincipalAudience{Kind: "agent-host", Name: p.Audience}, PrincipalAdmissionCall{Source: PrincipalLocalSource, Tool: tool, Effect: effect, Count: false}, skills, at)
	data, err := p.askPort(ctx, read)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	answer, ok := principalAnswer(data, read.ReadVersion)
	if !ok {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	return answer, nil
}

// AdmitPrincipalRuntimeCall is an acting Runtime call's admission: its source record under the run's
// agent-host audience, effect act. The host dispatches it, so the final admission counts.
func (p *OpenedPrincipal) AdmitPrincipalRuntimeCall(ctx context.Context, tool string, count bool, skills PrincipalSkills) (*PrincipalRefusal, error) {
	return p.AdmitPrincipalCall(ctx, PrincipalCall{Audience: &PrincipalAudience{Kind: "agent-host", Name: p.Audience}, Source: PrincipalRuntimeSource, Tool: tool, Effect: "act", Skills: skills}, count)
}

// SkillLoadRead is whether a skill loads into this run only on the issuing host's skill-load read: a
// delegated run at read version "2" (ADR-0030). An undelegated run, and one at "1", makes none.
func (p *OpenedPrincipal) SkillLoadRead() bool { return p != nil && p.ReadVersion == "2" }

// HasSkillLoadPort is whether the host supplied the skill-load port.
func (p *OpenedPrincipal) HasSkillLoadPort() bool { return p != nil && p.skillLoad != nil }

// AdmitPrincipalSkillLoad is the skill-load read (RFC 0030 §2a, ADR-0030), made after the loader's own
// checks and its budget claim: step 8 at the host's time (no read where it refuses), then the issuing
// host's answer, read afresh through the skill-load port. loaded is the set already loaded; the read
// never names the skill among them. It returns nil where the load is admitted; a load whose ctx ends
// while it waits returns ctx's error. It counts nothing and is never retried at another version.
func (p *OpenedPrincipal) AdmitPrincipalSkillLoad(ctx context.Context, skill PrincipalSkill, loaded []PrincipalSkill) (*PrincipalRefusal, error) {
	at, ok := p.hostTime()
	if !ok {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	for _, l := range p.Chain.Links {
		if at.Before(l.IssuedAt) {
			return &PrincipalRefusal{Name: "not-yet-valid"}, nil
		}
	}
	for _, l := range p.Chain.Links {
		if !at.Before(l.ExpiresAt) {
			return &PrincipalRefusal{Name: "expired"}, nil
		}
	}
	port := p.skillLoad
	if port == nil {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	before := []PrincipalSkill{}
	for _, held := range loaded {
		if held.ID != skill.ID {
			before = append(before, held)
		}
	}
	read := PrincipalSkillLoadRead{Host: p.Chain.Links[0].Host, Audience: PrincipalAudience{Kind: "agent-host", Name: p.Audience}, Chain: append([]string(nil), p.Chain.Digests...), Skill: skill, Skills: before, At: PrincipalTime(at)}
	data, err := principalAsk(ctx, func(bounded context.Context) ([]byte, error) { return port(bounded, read) })
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	answer, ok := principalSkillLoadAnswer(data)
	if !ok {
		return &PrincipalRefusal{Name: "admission-unknown"}, nil
	}
	return answer, nil
}

// PrincipalsChanged is whether a resume runs under other principals than it began under: another
// subject, root actor or issuing host, or a delegation only one side has. A re-issued or narrowed chain
// of the same three is not.
func PrincipalsChanged(saved *contract.RunPrincipal, current *PrincipalRecord) bool {
	if saved == nil || current == nil {
		return (saved == nil) != (current == nil)
	}
	return saved.Subject.Kind != current.Subject.Kind || saved.Subject.Issuer != current.Subject.Issuer || saved.Subject.Subject != current.Subject.Subject ||
		saved.RootActor != current.RootActor || saved.Actor.Host != current.Host
}

// HoldsDelegation is whether a run has a delegation to open: one given to it, or a checkpoint it is
// restored from that carries one.
func HoldsDelegation(input *Input) bool {
	return input != nil && (input.Principal != nil || input.Execution != nil && input.Execution.Principal != nil)
}

// RequireOpenedPrincipal holds a delegated run's child to the run's opened principal: it starts under
// it, never without it, on every path that reaches a child, whatever opened or did not open before it.
func RequireOpenedPrincipal(opened *OpenedPrincipal, input *Input) error {
	if opened == nil && HoldsDelegation(input) {
		return failure.Authored("stale-state", "The run's delegation is not open, so no child of it starts. Nothing was sent.", "context")
	}
	return nil
}

// PrincipalRefusalDetail is what the model and the host are told of a refused call; it repeats no
// statement, key or credential.
func PrincipalRefusalDetail(tool string, refusal PrincipalRefusal) string {
	named := refusal.Name
	if refusal.Reason != "" {
		named += " (" + refusal.Reason + ")"
	}
	return tool + " was not run: the delegation this run acts under does not admit it (" + named + "). Nothing was changed. Do not retry it; say what could not be done."
}

func principalExact(v *Value, members ...string) bool {
	if !v.IsObject() || len(v.Keys()) != len(members) {
		return false
	}
	for _, m := range members {
		if !v.Has(m) {
			return false
		}
	}
	return true
}

func principalString(v *Value) (string, bool) {
	if v == nil || v.Kind() != KindString {
		return "", false
	}
	return v.Str(), true
}

// validPrincipalValue reports a principal record member of its exact form (run-principal.json).
func validPrincipalValue(v *Value) bool {
	if !principalExact(v, "actor", "rootActor", "subject", "delegation", "chain") {
		return false
	}
	if root, ok := principalString(v.Get("rootActor")); !ok || !principalOpaque.MatchString(root) {
		return false
	}
	actor, subject, delegation, chain := v.Get("actor"), v.Get("subject"), v.Get("delegation"), v.Get("chain")
	agent, ok1 := principalString(actor.Get("agent"))
	host, ok2 := principalString(actor.Get("host"))
	if !principalExact(actor, "agent", "host", "software") || !ok1 || !ok2 || !principalOpaque.MatchString(agent) || !PrincipalFlatToken(host) {
		return false
	}
	software := actor.Get("software")
	switch {
	case principalExact(software, "package", "version"):
		p, ok1 := principalString(software.Get("package"))
		ver, ok2 := principalString(software.Get("version"))
		if !ok1 || !ok2 || p == "" || ver == "" {
			return false
		}
	case principalExact(software, "harness"):
		h, ok := principalString(software.Get("harness"))
		if !ok || !principalDigest.MatchString(h) {
			return false
		}
	default:
		return false
	}
	kind, ok1 := principalString(subject.Get("kind"))
	issuer, ok2 := principalString(subject.Get("issuer"))
	sub, ok3 := principalString(subject.Get("subject"))
	if !principalExact(subject, "kind", "issuer", "subject") || !ok1 || !ok2 || !ok3 || (kind != "person" && kind != "service") || issuer == "" || sub == "" {
		return false
	}
	id, ok1 := principalString(delegation.Get("id"))
	digest, ok2 := principalString(delegation.Get("digest"))
	if !principalExact(delegation, "id", "digest") || !ok1 || !ok2 || !principalOpaque.MatchString(id) || !principalDigest.MatchString(digest) {
		return false
	}
	if chain == nil || !chain.IsArray() || chain.Len() < 1 || chain.Len() > PrincipalMaxDepth+1 {
		return false
	}
	for _, item := range chain.Items() {
		if s, ok := principalString(item); !ok || !principalDigest.MatchString(s) {
			return false
		}
	}
	last, _ := principalString(chain.Items()[chain.Len()-1])
	return last == digest
}

// Contract is the record member as the generated contract type.
func (r PrincipalRecord) Contract() *contract.RunPrincipal {
	var out contract.RunPrincipal
	if err := json.Unmarshal(r.Value().JSON(), &out); err != nil {
		return nil
	}
	return &out
}

// Contract is the refusal as the generated contract type.
func (r PrincipalRefusal) Contract() *contract.RunPrincipalRefusal {
	var out contract.RunPrincipalRefusal
	if err := json.Unmarshal(r.Value().JSON(), &out); err != nil {
		return nil
	}
	return &out
}

// OpenRunPrincipal opens a run's principal for its session: a refused chain or an unreadable input ends
// the run before anything is sent, by name (configuration).
func OpenRunPrincipal(input *RunPrincipal, parent *OpenedPrincipal) (*OpenedPrincipal, error) {
	var opened *OpenedPrincipal
	var err error
	if parent != nil {
		opened, err = OpenChildPrincipal(parent, input)
	} else {
		opened, err = OpenPrincipal(input)
	}
	var refused *DelegationRefused
	switch {
	case errors.As(err, &refused):
		return nil, failure.Authored("configuration", "The run's delegation is refused ("+refused.Refusal.Name+"). Nothing was sent.", "context")
	case err != nil:
		return nil, failure.Authored("configuration", "The run's principal is invalid. Nothing was sent.", "context")
	}
	return opened, nil
}
