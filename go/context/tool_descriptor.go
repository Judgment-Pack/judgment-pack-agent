package runcontext

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// ToolDescriptorDigest is the per-tool descriptor digest by the reference gateway's definition (#377,
// ADR-0030, *The library's descriptor digest*; spec RFC 0030 §2a, *Which digest version is*): sha256: and
// the SHA-256 of the exact bytes of the tool's descriptor object as its server's tools/list reported it,
// every member included (the ones no display shows among them), never a canonical form. descriptor is
// those bytes: one JSON object, nothing around it, strict (UTF-8, no lone surrogate, no duplicate name),
// at most 327680 bytes, whose name is the declared tool's. Anything else is refused.
func ToolDescriptorDigest(descriptor []byte, name string) (string, error) {
	if len(descriptor) < 2 || len(descriptor) > DescriptorSnapshotBytes {
		return "", errors.New("tool descriptor: not 2 to 327680 bytes")
	}
	data := append([]byte{}, descriptor...)
	if data[0] != '{' || data[len(data)-1] != '}' {
		return "", errors.New("tool descriptor: not one JSON object with nothing around it")
	}
	value, err := descriptorJSON(data, false)
	if err != nil {
		return "", errors.New("tool descriptor: not strict JSON")
	}
	object, ok := value.(map[string]any)
	if !ok {
		return "", errors.New("tool descriptor: not one JSON object with nothing around it")
	}
	if given, ok := object["name"].(string); !ok || given != name {
		return "", errors.New("tool descriptor: its name is not the declared tool name")
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
