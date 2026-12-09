package github

import "encoding/json"

// ValidSourceJSON rejects malformed JSON and invalid Unicode before decoding
// can silently replace ill-formed source data.
func ValidSourceJSON(data []byte) bool { return json.Valid(data) && validJSONUnicode(data) }
