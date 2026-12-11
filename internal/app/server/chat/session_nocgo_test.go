//go:build !cgo

package chat

import (
	"strings"
	"testing"
	data_client "xiaozhi-esp32-server-golang/internal/data/client"
)

func TestAutomaticListeningWithoutCGORequiresCloudEndpointing(t *testing.T) {
	s := newDetectDebounceTestSession(t)
	s.clientState.ListenMode = "auto"
	s.beginListenStart()
	err := s.validateListenCapabilities()
	if err == nil || !strings.Contains(err.Error(), "cloud VAD") {
		t.Fatalf("expected endpointing error, got %v", err)
	}
	if s.clientState.GetListenPhase() != data_client.ListenPhaseIdle {
		t.Fatal("rejected listen must return to idle")
	}
}

func TestManualAndCloudListeningWithoutCGO(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		autoEnd bool
	}{{"manual", false}, {"auto", true}, {"realtime", true}} {
		s := newDetectDebounceTestSession(t)
		s.clientState.ListenMode = tc.mode
		s.clientState.Asr.AutoEnd = tc.autoEnd
		if err := s.validateListenCapabilities(); err != nil {
			t.Errorf("%s: %v", tc.mode, err)
		}
	}
}
