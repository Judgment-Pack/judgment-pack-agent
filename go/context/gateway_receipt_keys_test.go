package runcontext

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"
)

// The vectors gateway v0.44.1's own code made (contract/testdata/taxonomy/gateway-receipt-keys.json).
type receiptKeyCase struct {
	Name      string         `json:"name"`
	Trust     map[string]any `json:"trust"`
	Admission *string        `json:"admission"`
	Receipt   map[string]any `json:"receipt"`
}

func receiptKeyCases(t *testing.T) []receiptKeyCase {
	t.Helper()
	raw, err := os.ReadFile("../../contract/testdata/taxonomy/gateway-receipt-keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Cases []receiptKeyCase }
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) != 4 {
		t.Fatalf("%d cases", len(file.Cases))
	}
	return file.Cases
}

// keyedVerify runs VerifyGatewayResult on the synthetic envelope (no endpoint) carrying receipt,
// under trust, and reports whether it verified.
// clockAt sets the verifier's clock to stamp for the rest of the test: the vectors and the rigs are
// served at 2026-10-25T00:00:10Z.
func clockAt(t *testing.T, stamp string) {
	t.Helper()
	at, ok := gatewayStamp(stamp)
	if !ok {
		t.Fatalf("stamp %q", stamp)
	}
	before := gatewayClock
	gatewayClock = func() time.Time { return at }
	t.Cleanup(func() { gatewayClock = before })
}

const receiptServedAt = "2026-10-25T00:00:10Z"

func keyedVerify(t *testing.T, receipt map[string]any, trust *GatewayReceiptTrust) bool {
	t.Helper()
	return keyedVerifyIn(t, context.Background(), receipt, trust)
}

func keyedVerifyIn(t *testing.T, ctx context.Context, receipt map[string]any, trust *GatewayReceiptTrust) bool {
	t.Helper()
	v := receiptVectors(t)
	envelope, _, _ := syntheticReceipt(t, v, nil)
	envelope["receipt"] = receipt
	_, _, err := VerifyGatewayResult(ctx, receiptOuter(t, envelope), trust, receiptApproval(nil), receiptSnapshot(nil), v.Tool, v.Args, GatewayExecutionContext{ReceiptSession: v.Session}, GatewayReceiptEnvelopeBytes)
	return err == nil
}

func caseTrust(c receiptKeyCase, admission func(context.Context, string) ([]byte, error)) *GatewayReceiptTrust {
	alg, _ := c.Trust["alg"].(string)
	return &GatewayReceiptTrust{PublicKey: c.Trust["publicKey"].(string), Alg: alg, Authority: c.Trust["authority"].(string), Admission: admission}
}

func lookupOf(line *string, asked *[]string) func(context.Context, string) ([]byte, error) {
	return func(_ context.Context, keyID string) ([]byte, error) {
		*asked = append(*asked, keyID)
		if line == nil {
			return nil, nil
		}
		return []byte(*line), nil
	}
}

func TestGatewayReceiptKeyVectorsVerify(t *testing.T) {
	clockAt(t, receiptServedAt)
	v := receiptVectors(t)
	envelope, _, _ := syntheticReceipt(t, v, nil)
	core := maps.Clone(envelope["receipt"].(map[string]any))
	for _, name := range []string{"signature", "keyId"} {
		delete(core, name)
	}
	for _, c := range receiptKeyCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			// the vectors sign the synthetic receipt's core, with keyId, alg and servedAt set
			signed := maps.Clone(c.Receipt)
			for _, name := range []string{"signature", "keyId", "alg", "servedAt"} {
				delete(signed, name)
			}
			if string(receiptJSON(signed)) != string(receiptJSON(core)) {
				t.Fatalf("the vector's core drifted from the synthetic receipt's:\n%s\n%s", receiptJSON(signed), receiptJSON(core))
			}
			var asked []string
			if !keyedVerify(t, c.Receipt, caseTrust(c, lookupOf(c.Admission, &asked))) {
				t.Fatal("refused")
			}
			if admitted := strings.HasSuffix(c.Name, "-admitted"); admitted != (len(asked) == 1) || admitted && asked[0] != c.Receipt["keyId"] {
				t.Fatalf("lookups %v", asked)
			}
			if GatewayTrustProblem(caseTrust(c, nil)) != "" {
				t.Fatal("the vector's trust is refused")
			}
			// Without a lookup an admitted key's receipt is refused, as before; a pinned one verifies.
			if keyedVerify(t, c.Receipt, caseTrust(c, nil)) == strings.HasSuffix(c.Name, "-admitted") {
				t.Fatal("verdict without a lookup")
			}
		})
	}
}

func TestGatewayReceiptKeyVectorsRefuseChanges(t *testing.T) {
	clockAt(t, receiptServedAt)
	n := elliptic.P256().Params().N
	for _, c := range receiptKeyCases(t) {
		es256 := c.Trust["alg"] == GatewayAlgES256
		check := func(t *testing.T, what string, receipt map[string]any, trust *GatewayReceiptTrust) {
			t.Helper()
			if keyedVerify(t, receipt, trust) {
				t.Fatalf("%s: verified", what)
			}
		}
		t.Run(c.Name, func(t *testing.T) {
			var asked []string
			lookup := lookupOf(c.Admission, &asked)
			with := func(name string, value any) map[string]any {
				r := maps.Clone(c.Receipt)
				if value == nil {
					delete(r, name)
				} else {
					r[name] = value
				}
				return r
			}
			check(t, "a signed member changed", with("resultDigest", "sha256:"+strings.Repeat("0", 64)), caseTrust(c, lookup))
			check(t, "an unknown alg", with("alg", "EdDSA"), caseTrust(c, lookup))
			if es256 {
				check(t, "the alg member dropped", with("alg", nil), caseTrust(c, lookup))
				// the same signature with s replaced by n − s: valid ECDSA, high S
				sig, _ := hex.DecodeString(c.Receipt["signature"].(string))
				s := new(big.Int).Sub(n, new(big.Int).SetBytes(sig[32:]))
				s.FillBytes(sig[32:])
				check(t, "high S", with("signature", hex.EncodeToString(sig)), caseTrust(c, lookup))
				// the pin given without its algorithm is no Ed25519 key: refused as trust
				if GatewayTrustProblem(&GatewayReceiptTrust{PublicKey: c.Trust["publicKey"].(string), Authority: "gateway:test"}) == "" {
					t.Fatal("a P-256 key pinned as Ed25519")
				}
			} else {
				check(t, "alg ES256 on an Ed25519 receipt", with("alg", GatewayAlgES256), caseTrust(c, lookup))
				if GatewayTrustProblem(&GatewayReceiptTrust{PublicKey: c.Trust["publicKey"].(string), Alg: GatewayAlgES256, Authority: "gateway:test"}) == "" {
					t.Fatal("an Ed25519 key pinned as ES256")
				}
			}
			if c.Admission != nil {
				check(t, "servedAt changed", with("servedAt", "2026-10-25T01:00:10Z"), caseTrust(c, lookup))
				check(t, "servedAt dropped", with("servedAt", nil), caseTrust(c, lookup))
				changed := strings.Replace(*c.Admission, `"windowBound":300`, `"windowBound":3600`, 1)
				if changed == *c.Admission {
					t.Fatal("the admission's window bound is not 300")
				}
				check(t, "an admission changed", c.Receipt, caseTrust(c, lookupOf(&changed, &asked)))
				failing := func(context.Context, string) ([]byte, error) { return []byte(*c.Admission), errors.New("unreachable") }
				check(t, "a lookup that failed", c.Receipt, caseTrust(c, failing))
			}
		})
	}
}

func TestGatewayReceiptTrustAlgorithm(t *testing.T) {
	p256 := elliptic.MarshalCompressed(elliptic.P256(), elliptic.P256().Params().Gx, elliptic.P256().Params().Gy)
	uncompressed := elliptic.Marshal(elliptic.P256(), elliptic.P256().Params().Gx, elliptic.P256().Params().Gy) //nolint:staticcheck // the refused form
	// the first x whose x³ − 3x + b is no square modulo p: no point has it
	offCurve := append([]byte{2}, make([]byte, 32)...)
	for offCurve[32] = 1; ; offCurve[32]++ {
		if x, _ := elliptic.UnmarshalCompressed(elliptic.P256(), offCurve); x == nil {
			break
		}
	}
	for _, c := range []struct {
		name, alg, key string
		ok             bool
	}{
		{"ed25519", "", strings.Repeat("ab", 32), true},
		{"es256", GatewayAlgES256, hex.EncodeToString(p256), true},
		{"es256 uncompressed", GatewayAlgES256, hex.EncodeToString(uncompressed), false},
		{"es256 off the curve", GatewayAlgES256, hex.EncodeToString(offCurve), false},
		{"es256 prefix 04", GatewayAlgES256, "04" + hex.EncodeToString(p256[1:]), false},
		{"es256 upper case", GatewayAlgES256, strings.ToUpper(hex.EncodeToString(p256)), false},
		{"lower-case alg", "es256", hex.EncodeToString(p256), false},
		{"unknown alg", "EdDSA", strings.Repeat("ab", 32), false},
		{"ed25519 named", "Ed25519", strings.Repeat("ab", 32), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := GatewayTrustProblem(&GatewayReceiptTrust{PublicKey: c.key, Alg: c.alg, Authority: "gateway:test"}) == ""; got != c.ok {
				t.Fatalf("admitted=%v", got)
			}
		})
	}
}

// --- admissions made here, one rule at a time ---------------------------------------------------

type testSigner struct {
	alg  string
	ed   ed25519.PrivateKey
	p256 *ecdsa.PrivateKey
}

func newTestSigner(t *testing.T, alg string) testSigner {
	t.Helper()
	if alg == GatewayAlgES256 {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return testSigner{alg: alg, p256: k}
	}
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return testSigner{alg: alg, ed: k}
}

func (s testSigner) public() []byte {
	if s.alg == GatewayAlgES256 {
		return elliptic.MarshalCompressed(elliptic.P256(), s.p256.X, s.p256.Y)
	}
	return s.ed.Public().(ed25519.PublicKey)
}

func (s testSigner) keyID() string { return receiptHash(s.public())[7:39] }

// sign is the gateway's signature: Ed25519, or ES256 as r||s with low S.
func (s testSigner) sign(t *testing.T, message []byte) []byte {
	t.Helper()
	if s.alg != GatewayAlgES256 {
		return ed25519.Sign(s.ed, message)
	}
	digest := sha256.Sum256(message)
	r, sv, err := ecdsa.Sign(rand.Reader, s.p256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	n := elliptic.P256().Params().N
	if sv.Cmp(new(big.Int).Rsh(n, 1)) > 0 {
		sv.Sub(n, sv)
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	sv.FillBytes(out[32:])
	return out
}

func signRecord(t *testing.T, s testSigner, prefix string, record map[string]any) {
	t.Helper()
	delete(record, "signature")
	record["signature"] = hex.EncodeToString(s.sign(t, append([]byte(prefix), receiptJSON(record)...)))
}

type admissionRig struct {
	pin, admitted testSigner
	admission     map[string]any
	receipt       map[string]any
}

func newAdmissionRig(t *testing.T, alg string) *admissionRig {
	t.Helper()
	rig := &admissionRig{pin: newTestSigner(t, alg), admitted: newTestSigner(t, alg)}
	rig.admission = map[string]any{"admissionVersion": "1", "kind": "key-admission", "keyId": rig.pin.keyID(), "admittedKey": hex.EncodeToString(rig.admitted.public()), "admittedKeyId": rig.admitted.keyID(), "instance": strings.Repeat("c", 32), "notBefore": "2026-10-25T00:00:00Z", "notAfter": "2026-10-25T00:05:00Z", "windowBound": 300}
	if alg == GatewayAlgES256 {
		rig.admission["alg"] = GatewayAlgES256
	}
	envelope, _, _ := syntheticReceipt(t, receiptVectors(t), nil)
	rig.receipt = envelope["receipt"].(map[string]any)
	rig.receipt["servedAt"] = "2026-10-25T00:00:10Z"
	rig.receipt["keyId"] = rig.admitted.keyID()
	if alg == GatewayAlgES256 {
		rig.receipt["alg"] = GatewayAlgES256
	}
	return rig
}

// verify signs the admission with signer (the pin where nil) and the receipt with the admitted
// key, then verifies under the pin.
func (rig *admissionRig) verify(t *testing.T, admissionSigner *testSigner, receiptSigner *testSigner) bool {
	t.Helper()
	if admissionSigner == nil {
		admissionSigner = &rig.pin
	}
	if receiptSigner == nil {
		receiptSigner = &rig.admitted
	}
	signRecord(t, *admissionSigner, "judgment-pack-gateway/key-admission/1:", rig.admission)
	signRecord(t, *receiptSigner, "judgment-pack-gateway/receipt/3:", rig.receipt)
	line := receiptJSON(rig.admission)
	alg := rig.pin.alg
	trust := &GatewayReceiptTrust{PublicKey: hex.EncodeToString(rig.pin.public()), Alg: alg, Authority: "gateway:test", Admission: func(_ context.Context, keyID string) ([]byte, error) {
		if keyID != rig.receipt["keyId"] {
			t.Fatalf("asked for %s", keyID)
		}
		return line, nil
	}}
	return keyedVerify(t, rig.receipt, trust)
}

func TestGatewayReceiptAdmissionRules(t *testing.T) {
	clockAt(t, receiptServedAt)
	for _, alg := range []string{"", GatewayAlgES256} {
		name := map[string]string{"": "ed25519", GatewayAlgES256: "es256"}[alg]
		other := map[string]string{"": GatewayAlgES256, GatewayAlgES256: ""}[alg]
		cases := []struct {
			name   string
			change func(t *testing.T, rig *admissionRig) (admissionSigner, receiptSigner *testSigner)
			ok     bool
		}{
			{"as made", func(*testing.T, *admissionRig) (a, r *testSigner) { return }, true},
			{"servedAt at notBefore", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.receipt["servedAt"] = "2026-10-25T00:00:00Z"
				return
			}, true},
			{"servedAt a second before notAfter", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.receipt["servedAt"] = "2026-10-25T00:04:59Z"
				return
			}, true},
			{"servedAt at hour 24, the next day's midnight to a lax reader", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.receipt["servedAt"] = "2026-10-24T24:00:00Z"
				return
			}, false},
			{"servedAt at notAfter", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.receipt["servedAt"] = "2026-10-25T00:05:00Z"
				return
			}, false},
			{"servedAt before notBefore", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.receipt["servedAt"] = "2026-10-24T23:59:59Z"
				return
			}, false},
			{"servedAt not a stamp", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.receipt["servedAt"] = "2026-10-25T00:00:10.000Z"
				return
			}, false},
			{"window longer than its bound", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["notAfter"] = "2026-10-25T00:05:01Z"
				return
			}, false},
			{"window of the whole ceiling", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["notAfter"], rig.admission["windowBound"] = "2026-10-25T01:00:00Z", 3600
				return
			}, true},
			{"bound above the ceiling", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["windowBound"] = 3601
				return
			}, false},
			{"bound zero", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["windowBound"] = 0
				return
			}, false},
			{"notAfter before notBefore", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["notBefore"], rig.admission["notAfter"] = "2026-10-25T00:05:00Z", "2026-10-25T00:00:00Z"
				return
			}, false},
			{"stamp not canonical", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["notBefore"] = "2026-10-25T00:00:00+00:00"
				return
			}, false},
			{"signed by another key", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				o := newTestSigner(t, alg)
				return &o, nil
			}, false},
			{"signed by another key that names the pin", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				o := newTestSigner(t, alg)
				rig.admission["keyId"] = rig.pin.keyID()
				return &o, nil
			}, false},
			{"keyId not the pin's", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["keyId"] = strings.Repeat("d", 32)
				return
			}, false},
			{"admittedKeyId not the admitted key's", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				o := newTestSigner(t, alg)
				rig.admission["admittedKeyId"] = o.keyID()
				rig.receipt["keyId"] = o.keyID()
				return
			}, false},
			{"the receipt names another key id", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				o := newTestSigner(t, alg)
				rig.receipt["keyId"] = o.keyID()
				return nil, &o
			}, false},
			{"the receipt names another key id, signed by the admitted key", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.receipt["keyId"] = newTestSigner(t, alg).keyID()
				return
			}, false},
			{"the receipt names an unknown alg, signed by the admitted key", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.receipt["alg"] = "EdDSA"
				return
			}, false},
			{"the receipt signed by another key", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				o := newTestSigner(t, alg)
				return nil, &o
			}, false},
			{"the admission's alg not the pin's", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				if other == GatewayAlgES256 {
					rig.admission["alg"] = GatewayAlgES256
				} else {
					delete(rig.admission, "alg")
				}
				return
			}, false},
			{"a receipt of the other algorithm", func(t *testing.T, rig *admissionRig) (a, r *testSigner) {
				o := newTestSigner(t, other)
				rig.admission["admittedKey"], rig.admission["admittedKeyId"] = hex.EncodeToString(o.public()), o.keyID()
				rig.receipt["keyId"] = o.keyID()
				if other == GatewayAlgES256 {
					rig.receipt["alg"] = GatewayAlgES256
				} else {
					delete(rig.receipt, "alg")
				}
				return nil, &o
			}, false},
			{"a member more", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["note"] = "x"
				return
			}, false},
			{"version 2", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["admissionVersion"] = "2"
				return
			}, false},
			{"another kind", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["kind"] = "rotation"
				return
			}, false},
			{"instance not 32 hex", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["instance"] = "c"
				return
			}, false},
			{"bound a string", func(_ *testing.T, rig *admissionRig) (a, r *testSigner) {
				rig.admission["windowBound"] = "300"
				return
			}, false},
		}
		for _, c := range cases {
			t.Run(name+"/"+c.name, func(t *testing.T) {
				rig := newAdmissionRig(t, alg)
				a, r := c.change(t, rig)
				if got := rig.verify(t, a, r); got != c.ok {
					t.Fatalf("verified=%v", got)
				}
			})
		}
	}
}

// A receipt the pinned key signs, made here: verified, and refused where it names an unknown alg
// though the pin signed it so.
func TestGatewayReceiptPinnedKeySignsItsOwnAlgorithm(t *testing.T) {
	for _, alg := range []string{"", GatewayAlgES256} {
		for _, named := range []any{nil, "EdDSA", "es256", ""} {
			pin := newTestSigner(t, alg)
			envelope, _, _ := syntheticReceipt(t, receiptVectors(t), nil)
			receipt := envelope["receipt"].(map[string]any)
			receipt["keyId"] = pin.keyID()
			if alg == GatewayAlgES256 {
				receipt["alg"] = GatewayAlgES256
			}
			if named != nil {
				receipt["alg"] = named
			}
			signRecord(t, pin, "judgment-pack-gateway/receipt/3:", receipt)
			trust := &GatewayReceiptTrust{PublicKey: hex.EncodeToString(pin.public()), Alg: alg, Authority: "gateway:test"}
			if got := keyedVerify(t, receipt, trust); got != (named == nil) {
				t.Fatalf("alg %q, named %v: verified=%v", alg, named, got)
			}
		}
	}
}

// An admission of a weak Ed25519 key (the identity point) is refused, though the forged signature
// R = identity, S = 0 verifies under that key for any input: the admitted key is held to the §8.4
// key rule.
func TestGatewayReceiptAdmissionRefusesAWeakKey(t *testing.T) {
	clockAt(t, receiptServedAt)
	rig := newAdmissionRig(t, "")
	weak := append([]byte{1}, make([]byte, 31)...)
	weakID := gatewayDigest(weak)[7:39]
	rig.admission["admittedKey"] = hex.EncodeToString(weak)
	rig.admission["admittedKeyId"] = weakID
	rig.receipt["keyId"] = weakID
	signRecord(t, rig.pin, "judgment-pack-gateway/key-admission/1:", rig.admission)
	forged := append(append([]byte{}, weak...), make([]byte, 32)...)
	delete(rig.receipt, "signature")
	input := []byte("judgment-pack-gateway/receipt/3:" + descriptorCanonical(rig.receipt))
	if !ed25519.Verify(weak, input, forged) {
		t.Skip("this ed25519 refuses the forged signature itself")
	}
	rig.receipt["signature"] = hex.EncodeToString(forged)
	line := receiptJSON(rig.admission)
	trust := &GatewayReceiptTrust{PublicKey: hex.EncodeToString(rig.pin.public()), Authority: "gateway:test", Admission: func(context.Context, string) ([]byte, error) { return line, nil }}
	if keyedVerify(t, rig.receipt, trust) {
		t.Fatal("a receipt under an admitted identity key verified")
	}
}

func TestGatewayReceiptAdmissionBounds(t *testing.T) {
	clockAt(t, receiptServedAt)
	rig := newAdmissionRig(t, GatewayAlgES256)
	signRecord(t, rig.pin, "judgment-pack-gateway/key-admission/1:", rig.admission)
	signRecord(t, rig.admitted, "judgment-pack-gateway/receipt/3:", rig.receipt)
	line := receiptJSON(rig.admission)
	trust := func(b []byte) *GatewayReceiptTrust {
		return &GatewayReceiptTrust{PublicKey: hex.EncodeToString(rig.pin.public()), Alg: GatewayAlgES256, Authority: "gateway:test", Admission: func(context.Context, string) ([]byte, error) { return b, nil }}
	}
	if !keyedVerify(t, rig.receipt, trust(line)) {
		t.Fatal("refused")
	}
	padded := append(append([]byte{}, line...), make([]byte, GatewayAdmissionBytes)...)
	for i := len(line); i < len(padded); i++ {
		padded[i] = ' '
	}
	for name, b := range map[string][]byte{"over the bound": padded, "empty": {}, "not JSON": []byte("{"), "two statements": append(append(append([]byte{}, line...), '\n'), line...)} {
		if keyedVerify(t, rig.receipt, trust(b)) {
			t.Fatalf("%s: verified", name)
		}
	}
}

// An admitted key's receipt is served within GatewayAdmittedReceiptSkew of the verifier's clock:
// later, a short-lived key that leaked could sign receipts dated inside its old window. A receipt the
// pinned key signs is held to no clock.
func TestGatewayReceiptAdmittedKeyIsFresh(t *testing.T) {
	for _, alg := range []string{"", GatewayAlgES256} {
		for _, c := range []struct {
			clock string
			ok    bool
		}{
			{"2026-10-25T00:00:10Z", true},
			{"2026-10-25T00:05:10Z", true},  // served exactly the skew ago
			{"2026-10-25T00:05:11Z", false}, // a second more
			{"2026-10-24T23:55:10Z", true},  // served exactly the skew ahead
			{"2026-10-24T23:55:09Z", false},
			{"2026-12-04T00:00:00Z", false},
		} {
			clockAt(t, c.clock)
			rig := newAdmissionRig(t, alg)
			if got := rig.verify(t, nil, nil); got != c.ok {
				t.Fatalf("alg %q, clock %s: verified=%v", alg, c.clock, got)
			}
			pin := newTestSigner(t, alg)
			envelope, _, _ := syntheticReceipt(t, receiptVectors(t), nil)
			receipt := envelope["receipt"].(map[string]any)
			receipt["keyId"] = pin.keyID()
			if alg != "" {
				receipt["alg"] = alg
			}
			signRecord(t, pin, "judgment-pack-gateway/receipt/3:", receipt)
			if !keyedVerify(t, receipt, &GatewayReceiptTrust{PublicKey: hex.EncodeToString(pin.public()), Alg: alg, Authority: "gateway:test"}) {
				t.Fatalf("alg %q, clock %s: a pinned receipt was refused", alg, c.clock)
			}
		}
	}
}

// The lookup is asked only for a key id of 32 lowercase hex characters, and an answer it gives after
// the call was cancelled admits nothing.
func TestGatewayReceiptAdmissionLookupGuards(t *testing.T) {
	clockAt(t, receiptServedAt)
	for _, id := range []any{"../../x", strings.Repeat("A", 32), strings.Repeat("a", 31), 5, nil} {
		rig := newAdmissionRig(t, "")
		signRecord(t, rig.pin, "judgment-pack-gateway/key-admission/1:", rig.admission)
		rig.receipt["keyId"] = id
		signRecord(t, rig.admitted, "judgment-pack-gateway/receipt/3:", rig.receipt)
		asked := false
		trust := &GatewayReceiptTrust{PublicKey: hex.EncodeToString(rig.pin.public()), Authority: "gateway:test", Admission: func(context.Context, string) ([]byte, error) {
			asked = true
			return receiptJSON(rig.admission), nil
		}}
		if keyedVerify(t, rig.receipt, trust) || asked {
			t.Fatalf("key id %v: the lookup was asked=%v", id, asked)
		}
	}
	rig := newAdmissionRig(t, GatewayAlgES256)
	signRecord(t, rig.pin, "judgment-pack-gateway/key-admission/1:", rig.admission)
	signRecord(t, rig.admitted, "judgment-pack-gateway/receipt/3:", rig.receipt)
	line := receiptJSON(rig.admission)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	trust := &GatewayReceiptTrust{PublicKey: hex.EncodeToString(rig.pin.public()), Alg: GatewayAlgES256, Authority: "gateway:test", Admission: func(context.Context, string) ([]byte, error) {
		cancel()
		return line, nil
	}}
	if keyedVerifyIn(t, ctx, rig.receipt, trust) {
		t.Fatal("an admission answered after the call was cancelled admitted its key")
	}
}
