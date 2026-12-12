// Package opus is the server's PCM16/Opus interface. Each stream owns its codec state.
package opus

import (
	"time"

	pion "github.com/pion/opus"
)

const (
	AppAudio = pion.ApplicationAudio
	AppVoIP  = pion.ApplicationVoIP
)

type Encoder struct {
	codec            *pion.Encoder
	samplesPerSecond int // Interleaved PCM samples. Zero selects an explicit bitrate.
	lastFrameSize    int
}

func NewEncoder(sampleRate, channels int, app pion.Application) (*Encoder, error) {
	enc, err := pion.NewEncoder(pion.WithSampleRate(sampleRate), pion.WithChannels(channels),
		pion.WithApplication(app), pion.WithVBR(true))
	if err != nil {
		return nil, err
	}
	return &Encoder{codec: enc, samplesPerSecond: sampleRate * channels}, nil
}

// Encode accepts interleaved PCM16 and returns packet length in bytes.
func (e *Encoder) Encode(pcm []int16, out []byte) (int, error) {
	if e.samplesPerSecond != 0 && len(pcm) != 0 && len(pcm) != e.lastFrameSize {
		// Match libopus OPUS_AUTO: 60 bits per packet plus one bit per input sample.
		bps := e.samplesPerSecond + 60*e.samplesPerSecond/len(pcm)
		if err := e.codec.SetBitrate(bps); err != nil {
			return 0, err
		}
		e.lastFrameSize = len(pcm)
	}
	return e.codec.EncodePacket(pcm, out)
}

func (e *Encoder) SetBitrate(bps int) error {
	if err := e.codec.SetBitrate(bps); err != nil {
		return err
	}
	e.samplesPerSecond = 0
	return nil
}

func (e *Encoder) SetComplexity(value int) error { return e.codec.SetComplexity(value) }

type Decoder struct{ codec pion.Decoder }

func NewDecoder(sampleRate, channels int) (*Decoder, error) {
	dec, err := pion.NewDecoderWithOutput(sampleRate, channels)
	if err != nil {
		return nil, err
	}
	return &Decoder{codec: dec}, nil
}

// Decode writes interleaved PCM16 and returns samples per output channel.
func (d *Decoder) Decode(packet []byte, out []int16) (int, error) {
	return d.codec.DecodeToInt16(packet, out)
}
func (d *Decoder) DecodeFloat32(packet []byte, out []float32) (int, error) {
	return d.codec.DecodeToFloat32(packet, out)
}

type Repacketizer = pion.Repacketizer

func PacketDuration(packet []byte) (time.Duration, error) { return pion.PacketDuration(packet) }
