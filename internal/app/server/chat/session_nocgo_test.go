//go:build !cgo

package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
	"xiaozhi-esp32-server-golang/internal/codec/opus"
	data_audio "xiaozhi-esp32-server-golang/internal/data/audio"
	data_client "xiaozhi-esp32-server-golang/internal/data/client"
	"xiaozhi-esp32-server-golang/internal/domain/config/types"
)

func TestAutomaticListeningWithoutCGORequiresCloudEndpointing(t *testing.T) {
	s := newDetectDebounceTestSession(t)
	s.clientState.ListenMode = "auto"
	s.clientState.SetStatus(data_client.ClientStatusListening)
	s.clientState.SetClientVoiceStop(false)
	s.beginListenStart()
	err := s.validateListenCapabilities()
	if err == nil || !strings.Contains(err.Error(), "cloud VAD") {
		t.Fatalf("expected endpointing error, got %v", err)
	}
	if s.clientState.GetListenPhase() != data_client.ListenPhaseIdle {
		t.Fatal("rejected listen must return to idle")
	}
	if !s.clientState.GetClientVoiceStop() {
		t.Fatal("rejected listen must stop accepting audio frames")
	}
	if s.clientState.GetStatus() != data_client.ClientStatusInit {
		t.Fatalf("rejected listen status=%q, want %q", s.clientState.GetStatus(), data_client.ClientStatusInit)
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

func TestProcessVadAudioWithoutCGODoesNotBlockOnLocalVAD(t *testing.T) {
	viper.Set("resource_pools.min_size", 0)
	viper.Set("resource_pools.acquire_timeout", "3s")
	t.Cleanup(viper.Reset)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	state := &data_client.ClientState{
		Ctx:             ctx,
		Cancel:          cancel,
		DeviceID:        "nocgo-vad-guard-device",
		SessionID:       "nocgo-vad-guard-session",
		ListenMode:      "auto",
		OpusAudioBuffer: make(chan []byte, 16),
		InputAudioFormat: data_audio.AudioFormat{
			SampleRate:    16000,
			Channels:      1,
			FrameDuration: 20,
			Format:        "opus",
		},
		DeviceConfig: types.UConfig{
			Vad: types.VadConfig{
				Provider: "ten_vad",
				Config:   map[string]interface{}{"provider": "ten_vad"},
			},
			Asr: types.AsrConfig{
				Provider: "aliyun_qwen3",
				Config:   map[string]interface{}{"auto_end": false},
			},
		},
	}
	if err := state.InitAsr(); err != nil {
		t.Fatal(err)
	}

	enc, err := opus.NewEncoder(16000, 1, opus.AppAudio)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int16, 320)
	out := make([]byte, 512)
	n, err := enc.Encode(pcm, out)
	if err != nil {
		t.Fatal(err)
	}
	frame := append([]byte(nil), out[:n]...)

	asrMgr := NewASRManager(state, nil)
	asrMgr.ProcessVadAudio(ctx)

	// Send frames while auto listening without cloud VAD; must drop quickly without stalling on VAD pool.
	for i := 0; i < 5; i++ {
		state.OpusAudioBuffer <- frame
	}
	select {
	case unexpected := <-state.Asr.AsrAudioChannel:
		t.Fatalf("unexpected ASR audio forwarded without local or cloud VAD: %d samples", len(unexpected))
	case <-time.After(150 * time.Millisecond):
	}

	// Switching to manual mode on the same session must still process audio promptly.
	state.ListenMode = "manual"
	state.SetClientVoiceStop(false)
	state.OpusAudioBuffer <- frame

	select {
	case got := <-state.Asr.AsrAudioChannel:
		if len(got) == 0 {
			t.Fatal("expected non-empty manual PCM frame")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("ProcessVadAudio stalled on unavailable local VAD pool")
	}
}
