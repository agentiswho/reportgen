//go:build !linux

package github

func isolatedGHConfig() (string, func(), error) {
	return "", nil, &Error{Code: "GH_ISOLATION_UNAVAILABLE"}
}
