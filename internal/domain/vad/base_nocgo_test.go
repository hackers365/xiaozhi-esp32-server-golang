//go:build !cgo

package vad

import "testing"

func TestLocalVADUnavailableWithoutCGO(t *testing.T) {
	for _, provider := range []string{"silero_vad", "ten_vad", "webrtc_vad"} {
		v, err := AcquireVAD(provider, nil)
		if err == nil || v != nil {
			t.Fatalf("%s: expected unsupported provider", provider)
		}
	}
}
