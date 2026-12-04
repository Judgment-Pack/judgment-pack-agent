package runcontext

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"time"
)

// The keys a Gateway receipt is verified under (the gateway's ADR-0053 and ADR-0068). A receipt
// names its algorithm in its alg member, "ES256", exactly when a P-256 key signed it, inside what
// is signed; without the member it is Ed25519. The algorithm is taken from the receipt and from
// the key as it was given (the pin's alg, or the admission's), never from a key's length, and a
// receipt verifies only under a key given with its own algorithm.

// GatewayAlgES256 is the alg of a P-256 pin, receipt or admission: ECDSA over P-256 with SHA-256,
// the signature r||s (64 bytes, low S), the public key a compressed SEC 1 point (33 bytes).
const GatewayAlgES256 = "ES256"

const (
	// gatewayAdmissionContext is the admission statement's own signing prefix, so that an
	// admission is never read as a receipt, nor a receipt as an admission.
	gatewayAdmissionContext = "judgment-pack-gateway/key-admission/1:"
	// gatewayAdmissionWindowCeiling is the fixed bound on an admission's window, in seconds.
	gatewayAdmissionWindowCeiling = 3600
	// GatewayAdmissionBytes bounds the admission statement a host's lookup returns.
	GatewayAdmissionBytes = 16 << 10
	gatewayStampLayout    = "2006-01-02T15:04:05Z"
	// GatewayAdmittedReceiptSkew is how far a receipt an admitted key signed may be served from
	// the verifier's clock, either way. The package verifies a receipt when its call answers, so
	// the receipt's servedAt is the moment just past; the bound keeps a short-lived key that
	// leaked from signing receipts for later calls dated inside its old window.
	GatewayAdmittedReceiptSkew = 5 * time.Minute
)

// gatewayClock is the verifier's clock; tests set it.
var gatewayClock = time.Now

var (
	gatewayP256Order     = elliptic.P256().Params().N
	gatewayP256HalfOrder = new(big.Int).Rsh(gatewayP256Order, 1)
)

// gatewayKey is a public key with the algorithm it was given with: "" for Ed25519, or ES256.
type gatewayKey struct {
	alg string
	key []byte
}

func (k gatewayKey) keyID() string { return gatewayDigest(k.key)[7:39] }

// gatewayKeyHex is a key of alg written in lowercase hex, sound for alg, or false. checkEd25519
// holds an Ed25519 key to the gateway's §8.4 key rule; a pin's Ed25519 key is read as it always
// was (32 bytes of hex), so existing pins are unchanged.
func gatewayKeyHex(alg, text string, checkEd25519 bool) (gatewayKey, bool) {
	switch alg {
	case "":
		if !gatewayHex(text, ed25519.PublicKeySize) || checkEd25519 && PrincipalKeyProblem(text) != "" {
			return gatewayKey{}, false
		}
	case GatewayAlgES256:
		if !gatewayHex(text, 33) {
			return gatewayKey{}, false
		}
		raw, _ := hex.DecodeString(text)
		if _, ok := gatewayP256Key(raw); !ok {
			return gatewayKey{}, false
		}
	default:
		return gatewayKey{}, false
	}
	raw, _ := hex.DecodeString(text)
	return gatewayKey{alg: alg, key: raw}, true
}

// gatewayP256Key is the P-256 key a compressed SEC 1 point names: 33 bytes, the first 02 or 03, x
// below p, and a point on the curve. The uncompressed form and every other length are refused.
func gatewayP256Key(compressed []byte) (*ecdsa.PublicKey, bool) {
	if len(compressed) != 33 || compressed[0] != 2 && compressed[0] != 3 {
		return nil, false
	}
	x, y := elliptic.UnmarshalCompressed(elliptic.P256(), compressed)
	if x == nil {
		return nil, false
	}
	uncompressed := make([]byte, 65)
	uncompressed[0] = 4
	x.FillBytes(uncompressed[1:33])
	y.FillBytes(uncompressed[33:])
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), uncompressed)
	return key, err == nil
}

// gatewayRecordAlg is the algorithm a record's alg member names: Ed25519 ("") where it is absent,
// ES256 where it is exactly "ES256", and false for any other value.
func gatewayRecordAlg(record map[string]any) (string, bool) {
	v, present := record["alg"]
	if !present {
		return "", true
	}
	if v == GatewayAlgES256 {
		return GatewayAlgES256, true
	}
	return "", false
}

// gatewayVerifies is sig, alg's signature of input, under key: only where key was given with alg.
// An ES256 signature is r||s with 1 ≤ r ≤ n − 1 and 1 ≤ s ≤ (n − 1)/2 (low S), verified over
// SHA-256 of input; a DER one and a high-S one do not verify.
func gatewayVerifies(alg string, key gatewayKey, input, sig []byte) bool {
	if key.alg != alg {
		return false
	}
	switch alg {
	case "":
		return len(key.key) == ed25519.PublicKeySize && len(sig) == ed25519.SignatureSize && ed25519.Verify(key.key, input, sig)
	case GatewayAlgES256:
		if len(sig) != 64 {
			return false
		}
		public, ok := gatewayP256Key(key.key)
		if !ok {
			return false
		}
		r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
		if r.Sign() < 1 || r.Cmp(gatewayP256Order) >= 0 || s.Sign() < 1 || s.Cmp(gatewayP256HalfOrder) > 0 {
			return false
		}
		digest := sha256.Sum256(input)
		return ecdsa.Verify(public, digest[:], r, s)
	}
	return false
}

// gatewayStamp is s read as YYYY-MM-DDThh:mm:ssZ, an instant the calendar holds, written back to
// the same characters; anything else is no instant.
func gatewayStamp(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(gatewayStampLayout, s)
	if err != nil || t.UTC().Format(gatewayStampLayout) != s {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// gatewayAdmittedKey is the key an admission statement admits for keyID at servedAt, where the
// host's lookup returns one and it loads under the pin (the gateway's ADR-0068 §3): exactly its
// members; version 1 and kind key-admission; signed by the pinned key, under the pin's algorithm,
// over its own prefix; admittedKeyId the admitted key's key id and the receipt's keyId; the window
// at most its bound and the bound at most 3600 seconds; and the window covering servedAt,
// notBefore ≤ servedAt < notAfter. The lookup's bytes are evidence, never trusted: a statement
// that does not load admits nothing, and the receipt is refused. The receipt's servedAt must also be
// within GatewayAdmittedReceiptSkew of the verifier's clock: the statement's window alone binds the
// receipt only to the time the short-lived key signed into it.
func gatewayAdmittedKey(ctx context.Context, trust *GatewayReceiptTrust, pin gatewayKey, keyID string, servedAt any) (gatewayKey, bool) {
	none := gatewayKey{}
	if trust.Admission == nil || !gatewayHex(keyID, 16) {
		return none, false
	}
	at, ok := gatewayStamp(servedAt)
	if !ok {
		return none, false
	}
	if now := gatewayClock(); at.Before(now.Add(-GatewayAdmittedReceiptSkew)) || at.After(now.Add(GatewayAdmittedReceiptSkew)) {
		return none, false
	}
	line, err := trust.Admission(ctx, keyID)
	if err != nil || len(line) == 0 || len(line) > GatewayAdmissionBytes || ctx.Err() != nil {
		return none, false
	}
	parsed, err := descriptorJSON(line, true)
	if err != nil {
		return none, false
	}
	statement, ok := parsed.(map[string]any)
	if !ok || !descriptorMembers(statement, []string{"admissionVersion", "kind", "keyId", "admittedKey", "admittedKeyId", "instance", "notBefore", "notAfter", "windowBound", "signature"}, []string{"alg"}) {
		return none, false
	}
	if statement["admissionVersion"] != "1" || statement["kind"] != "key-admission" || statement["keyId"] != pin.keyID() {
		return none, false
	}
	alg, ok := gatewayRecordAlg(statement)
	if !ok || alg != pin.alg {
		return none, false
	}
	admittedHex, _ := statement["admittedKey"].(string)
	admitted, ok := gatewayKeyHex(alg, admittedHex, true)
	if !ok {
		return none, false
	}
	admittedKeyID, _ := statement["admittedKeyId"].(string)
	instance, _ := statement["instance"].(string)
	if !gatewayHex(admittedKeyID, 16) || !gatewayHex(instance, 16) || admittedKeyID != admitted.keyID() || admittedKeyID != keyID {
		return none, false
	}
	notBefore, okBefore := gatewayStamp(statement["notBefore"])
	notAfter, okAfter := gatewayStamp(statement["notAfter"])
	bound, okBound := statement["windowBound"].(int64)
	if !okBefore || !okAfter || !notBefore.Before(notAfter) || !okBound || bound < 1 || bound > gatewayAdmissionWindowCeiling || notAfter.Sub(notBefore) > time.Duration(bound)*time.Second {
		return none, false
	}
	signatureHex, _ := statement["signature"].(string)
	if !gatewayHex(signatureHex, 64) {
		return none, false
	}
	signature, _ := hex.DecodeString(signatureHex)
	unsigned := map[string]any{}
	for k, v := range statement {
		if k != "signature" {
			unsigned[k] = v
		}
	}
	if !gatewayVerifies(alg, pin, []byte(gatewayAdmissionContext+descriptorCanonical(unsigned)), signature) {
		return none, false
	}
	if at.Before(notBefore) || !at.Before(notAfter) {
		return none, false
	}
	return admitted, true
}

// gatewayReceiptKey is the key the receipt's keyId names: the pinned key, or a key an admission
// the host's lookup returns admits at the receipt's servedAt.
func gatewayReceiptKey(ctx context.Context, trust *GatewayReceiptTrust, receipt map[string]any) (gatewayKey, bool) {
	pin, ok := gatewayKeyHex(trust.Alg, trust.PublicKey, false)
	if !ok {
		return gatewayKey{}, false
	}
	keyID, _ := receipt["keyId"].(string)
	if keyID == pin.keyID() {
		return pin, true
	}
	return gatewayAdmittedKey(ctx, trust, pin, keyID, receipt["servedAt"])
}
