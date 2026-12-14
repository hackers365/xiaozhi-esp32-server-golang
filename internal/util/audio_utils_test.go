package util

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"reflect"
	"testing"
	"time"

	"xiaozhi-esp32-server-golang/internal/codec/opus"
)

func TestAudioDecoderRunOggOpusPassThrough(t *testing.T) {
	expectedPackets := [][]byte{
		{0x08, 0xAA, 0xBB},
		{0x08, 0xCC, 0xDD, 0xEE},
	}
	oggData := WrapOggOpusPackets(expectedPackets, 16000, 1, 320)

	outputChan := make(chan []byte, len(expectedPackets))
	decoder, err := CreateAudioDecoderWithSampleRate(context.Background(), newReadCloserWrapper(oggData), outputChan, 20, "ogg_opus", 16000)
	if err != nil {
		t.Fatalf("CreateAudioDecoderWithSampleRate 失败: %v", err)
	}

	if err := decoder.Run(time.Now().UnixMilli()); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}

	var actualPackets [][]byte
	for packet := range outputChan {
		actualPackets = append(actualPackets, packet)
	}

	if !reflect.DeepEqual(actualPackets, expectedPackets) {
		t.Fatalf("直通 packet 不一致，actual=%x expected=%x", actualPackets, expectedPackets)
	}
}

func TestGetAudioFormatByMimeTypeSupportsOggOpus(t *testing.T) {
	if got := GetAudioFormatByMimeType("audio/ogg"); got != "ogg_opus" {
		t.Fatalf("audio/ogg 应映射为 ogg_opus，实际为 %s", got)
	}
	if got := GetAudioFormatByMimeType("application/ogg"); got != "ogg_opus" {
		t.Fatalf("application/ogg 应映射为 ogg_opus，实际为 %s", got)
	}
	if got := GetAudioFormatByMimeType("audio/opus"); got != "opus" {
		t.Fatalf("audio/opus 应映射为 opus，实际为 %s", got)
	}
}

func TestAudioDecoderRunOggOpusRepacketizeTo60ms(t *testing.T) {
	sampleRate := 16000
	packets := makeTestOpusPackets(t, sampleRate, 1, 20, 120)
	oggData := WrapOggOpusPackets(packets, sampleRate, 1, sampleRate*20/1000)

	outputChan := make(chan []byte, 16)
	decoder, err := CreateAudioDecoderWithSampleRate(context.Background(), newReadCloserWrapper(oggData), outputChan, 60, "ogg_opus", sampleRate)
	if err != nil {
		t.Fatalf("CreateAudioDecoderWithSampleRate 失败: %v", err)
	}

	if err := decoder.Run(time.Now().UnixMilli()); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}

	var durations []int
	for packet := range outputChan {
		dur, err := opus.PacketDuration(packet)
		if err != nil {
			t.Fatalf("解析输出 packet 时长失败: %v", err)
		}
		durations = append(durations, int(dur.Milliseconds()))
	}

	expected := []int{60, 60}
	if !reflect.DeepEqual(durations, expected) {
		t.Fatalf("重组后的帧时长不符合预期，actual=%v expected=%v", durations, expected)
	}
}

func makeTestOpusPackets(t *testing.T, sampleRate int, channels int, frameDurationMs int, totalDurationMs int) [][]byte {
	t.Helper()

	frameSize := sampleRate * frameDurationMs / 1000
	totalSamples := sampleRate * totalDurationMs / 1000
	if frameSize <= 0 || totalSamples <= 0 {
		t.Fatalf("非法测试参数: frameSize=%d totalSamples=%d", frameSize, totalSamples)
	}

	enc, err := opus.NewEncoder(sampleRate, channels, opus.AppAudio)
	if err != nil {
		t.Fatalf("创建测试 Opus 编码器失败: %v", err)
	}

	pcm := make([]int16, totalSamples*channels)
	for i := 0; i < totalSamples; i++ {
		sample := int16(math.Sin(2*math.Pi*440*float64(i)/float64(sampleRate)) * 12000)
		for ch := 0; ch < channels; ch++ {
			pcm[i*channels+ch] = sample
		}
	}

	opusBuf := make([]byte, 1000)
	packets := make([][]byte, 0, totalSamples/frameSize)
	for offset := 0; offset < len(pcm); offset += frameSize * channels {
		end := offset + frameSize*channels
		if end > len(pcm) {
			end = len(pcm)
		}
		frame := make([]int16, frameSize*channels)
		copy(frame, pcm[offset:end])
		n, err := enc.Encode(frame, opusBuf)
		if err != nil {
			t.Fatalf("编码测试 Opus packet 失败: %v", err)
		}
		packet := make([]byte, n)
		copy(packet, opusBuf[:n])
		packets = append(packets, packet)
	}
	return packets
}

func TestRepacketizeVariableDuration(t *testing.T) {
	// Four 2.5 ms frames cover one 10 ms packet. Feed a full-size packet,
	// then eight short frames, then a 20 ms packet containing eight frames.
	short := []byte{0x80, 1}
	four := []byte{0x83, 4, 1, 1, 1, 1}
	eight := []byte{0x83, 8, 1, 1, 1, 1, 1, 1, 1, 1}
	packets := [][]byte{four, short, short, short, short, short, short, short, short, eight, short}
	input := WrapOggOpusPackets(packets, 24000, 1, 60)
	output := make(chan []byte, 10)
	decoder, err := CreateAudioDecoderWithSampleRate(context.Background(), newReadCloserWrapper(input), output, 10, "ogg_opus", 24000)
	if err != nil {
		t.Fatal(err)
	}
	if err = decoder.Run(time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	var got [][]byte
	for p := range output {
		got = append(got, p)
	}
	if !reflect.DeepEqual(got, [][]byte{four, four, four, four, four, short}) {
		t.Fatalf("unexpected output %x", got)
	}
}

func TestOpusFramesToWavStereo120ms(t *testing.T) {
	const rate = 24000
	enc, err := opus.NewEncoder(rate, 2, opus.AppAudio)
	if err != nil {
		t.Fatal(err)
	}
	var rp opus.Repacketizer
	buf := make([]byte, 4096)
	pcm := make([]int16, rate*20/1000*2)
	for i := range pcm {
		pcm[i] = int16(14000 * math.Sin(float64(i)*0.13))
	}
	for range 6 {
		n, err := enc.Encode(pcm, buf)
		if err != nil {
			t.Fatal(err)
		}
		if err = rp.Cat(buf[:n]); err != nil {
			t.Fatal(err)
		}
	}
	packet, err := rp.Out()
	if err != nil {
		t.Fatal(err)
	}
	wav, err := OpusFramesToWav([][]byte{packet}, rate, 2)
	if err != nil {
		t.Fatal(err)
	}
	decoded := make([]int16, rate*120/1000*2)
	dec, err := opus.NewDecoder(rate, 2)
	if err != nil {
		t.Fatal(err)
	}
	n, err := dec.Decode(packet, decoded)
	if err != nil || n*2 != len(decoded) {
		t.Fatal(n, err)
	}
	want, err := binary.Append(nil, binary.LittleEndian, decoded)
	if err != nil {
		t.Fatal(err)
	}
	index := bytes.Index(wav, []byte("data"))
	if index < 0 || len(wav) < index+8 || int(binary.LittleEndian.Uint32(wav[index+4:])) != len(want) || !bytes.Equal(wav[index+8:], want) {
		t.Fatalf("incorrect stereo WAV payload (%d bytes)", len(wav))
	}
}

func TestRepacketizeStopsImmediatelyWhenContextCanceledDuringEmit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	output := make(chan []byte) // unbuffered so emit blocks until cancel
	d := &AudioDecoder{
		ctx:                ctx,
		outputOpusChan:     output,
		perFrameDurationMs: 10,
		TargetAudioFormat:  "opus",
	}

	nextCalled := make(chan struct{}, 1)
	releaseNext := make(chan struct{})
	defer close(releaseNext)

	done := make(chan error, 1)
	go func() {
		four := []byte{0x83, 4, 1, 1, 1, 1} // 10 ms packet matching target
		done <- d.repacketizeOpusPackets(time.Now().UnixMilli(), 24000, four, func() ([]byte, error) {
			select {
			case nextCalled <- struct{}{}:
			default:
			}
			<-releaseNext
			return nil, context.Canceled
		})
	}()

	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected nil on context cancel, got %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("repacketizeOpusPackets blocked on nextPacket after context cancellation")
	}
	select {
	case <-nextCalled:
		t.Fatal("nextPacket should not be called after context was canceled during emit")
	default:
	}
}
