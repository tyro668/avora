package lmbp

import "testing"

func TestMetadataEndpointKinds(t *testing.T) {
	for _, tc := range []struct {
		url        string
		socket, ok bool
	}{{"https://test.example/p", false, true}, {"wss://test.example/p", true, true}, {"wss://test.example/p", false, false}, {"https://test.example/p", true, false}, {"https://user@test.example/p", false, false}, {"https://other.example/p", false, false}, {"ws://test.example/p", true, false}} {
		if validEndpoint(tc.url, "https://test.example", tc.socket) != tc.ok {
			t.Fatal(tc)
		}
	}
}
