package github

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestResponseRejectsMalformedUnicodeBeforeDecoding(t *testing.T) {
	for _, graphql := range []bool{false, true} {
		for _, value := range []string{string([]byte{0xff}), `\uD800`, `\uDC00`, `\uD800\u0041`} {
			body := fmt.Sprintf(`{"value":"%s"}`, value)
			if graphql {
				body = `{"data":` + body + `}`
			}
			raw := "HTTP/1.1 200 OK\r\n\r\n" + body
			response, err := parseResponse(execution{stdout: []byte(raw)}, graphql)
			if code(err) != "GH_RESPONSE_INVALID" || len(response.Body) != 0 {
				t.Fatal("malformed source content accepted")
			}
		}
		for _, tc := range []struct{ value, want string }{{`\uD83D\uDE00`, "😀"}, {`\\uD800`, `\uD800`}} {
			body := fmt.Sprintf(`{"value":"%s"}`, tc.value)
			if graphql {
				body = `{"data":` + body + `}`
			}
			response, err := parseResponse(execution{stdout: []byte("HTTP/1.1 200 OK\r\n\r\n" + body)}, graphql)
			if err != nil {
				t.Fatal("valid unicode rejected", err)
			}
			var decoded struct {
				Value string `json:"value"`
			}
			if json.Unmarshal(response.Body, &decoded) != nil || decoded.Value != tc.want {
				t.Fatal("valid source content changed")
			}
		}
	}
}
