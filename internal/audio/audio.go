// Package audio turns media streams into the 20 ms Opus frames Discord expects.
//
// A [Source] yields either Opus packets or PCM. A [Stream] buffers a source and
// applies volume at the last moment, so volume changes are heard immediately.
package audio

import "errors"

const (
	// SampleRate is the sample rate of all audio handled by this package.
	SampleRate = 48000
	// Channels is the channel count of all PCM handled by this package.
	Channels = 2
	// FrameSamples is the number of samples per channel in a 20 ms frame.
	FrameSamples = SampleRate / 50
)

// ErrBuffering means no audio is ready yet, but more is expected.
var ErrBuffering = errors.New("audio: buffering")

// Unit is one piece of audio. Exactly one field is set.
type Unit struct {
	Opus []byte    // one Opus packet
	PCM  []float32 // interleaved 48 kHz stereo samples
}

// Source is a sequential reader of audio. Read returns io.EOF at the end.
// Close may be called while Read is blocked and must unblock it.
type Source interface {
	Read() (Unit, error)
	Close() error
}

// packetSamples returns the duration of an Opus packet in samples per channel
// at 48 kHz, or 0 if the packet is malformed. See RFC 6716, section 3.1.
func packetSamples(p []byte) int {
	if len(p) == 0 {
		return 0
	}
	var frame int
	switch config := p[0] >> 3; {
	case config < 12: // SILK: 10, 20, 40, 60 ms
		frame = [...]int{480, 960, 1920, 2880}[config&3]
	case config < 16: // hybrid: 10, 20 ms
		frame = [...]int{480, 960}[config&1]
	default: // CELT: 2.5, 5, 10, 20 ms
		frame = 120 << (config & 3)
	}
	switch p[0] & 3 {
	case 0:
		return frame
	case 1, 2:
		return 2 * frame
	default:
		if len(p) < 2 {
			return 0
		}
		return int(p[1]&0x3f) * frame
	}
}
