package branding

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// BrandDigest binds an ordered metadata snapshot including every file hash.
// This is an integrity value, not a signature or proof of authenticity.
func BrandDigest(meta Metadata) string {
	data, _ := json.Marshal(meta)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
