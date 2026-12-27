package audio

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/thesyncim/gopus"
)

const (
	bufferUnits  = 250 // 5 seconds of 20 ms packets
	primePackets = 4   // decoded silently to warm up a cold decoder
	opusBitrate  = 128_000

	// FullVolume is the volume, in percent, at which audio is not altered.
	FullVolume = 100
)

type item struct {
	unit Unit
	err  error
}

// Stream buffers a Source and produces 20 ms Opus frames from it.
//
// NextFrame must be called from one goroutine. The other methods are safe for
// concurrent use.
type Stream struct {
	src    Source
	items  chan item
	closed chan struct{}
	once   sync.Once
	frames atomic.Int64

	end     error     // set once the source has ended
	pcm     []float32 // decoded audio not yet encoded
	recent  [][]byte  // last packets passed through, to prime the decoder
	warm    bool      // the decoder has followed the stream so far
	dec     *gopus.Decoder
	enc     *gopus.Encoder
	clipMem [Channels]float32
	decBuf  []float32
	encBuf  []byte
}

// NewStream starts buffering src and takes ownership of it. start is the
// position src begins at.
func NewStream(src Source, start time.Duration) *Stream {
	s := &Stream{src: src, items: make(chan item, bufferUnits), closed: make(chan struct{})}
	s.frames.Store(int64(start / (20 * time.Millisecond)))
	go s.fill()
	return s
}

func (s *Stream) fill() {
	for {
		unit, err := s.src.Read()
		select {
		case s.items <- item{unit, err}:
		case <-s.closed:
			return
		}
		if err != nil {
			return
		}
	}
}

// Close releases the source. It is safe to call more than once.
func (s *Stream) Close() {
	s.once.Do(func() {
		close(s.closed)
		s.src.Close()
	})
}

// Position returns how far into the song the audio is.
func (s *Stream) Position() time.Duration {
	return time.Duration(s.frames.Load()) * 20 * time.Millisecond
}

// NextFrame returns the next 20 ms of audio at the given volume in percent. It
// never blocks: it returns ErrBuffering if the source has fallen behind, and
// io.EOF or the source's error at the end.
//
// At FullVolume, 20 ms Opus packets are returned untouched. Anything else is
// decoded, scaled and encoded again.
func (s *Stream) NextFrame(volume int) ([]byte, error) {
	const need = FrameSamples * Channels
	for len(s.pcm) < need {
		unit, err := s.next()
		if errors.Is(err, ErrBuffering) {
			return nil, err
		}
		if err != nil {
			if len(s.pcm) == 0 {
				return nil, err
			}
			s.pcm = append(s.pcm, make([]float32, need-len(s.pcm))...) // pad the last frame
			break
		}
		if unit.PCM != nil {
			s.pcm = append(s.pcm, unit.PCM...)
			continue
		}
		if volume == FullVolume && len(s.pcm) == 0 && packetSamples(unit.Opus) == FrameSamples {
			s.remember(unit.Opus)
			s.warm = false
			s.frames.Add(1)
			return unit.Opus, nil
		}
		if err := s.decode(unit.Opus); err != nil {
			return nil, err
		}
	}

	frame := s.pcm[:need]
	gain := float32(volume) / FullVolume
	for i := range frame {
		frame[i] *= gain
	}
	gopus.PCMSoftClip(frame, Channels, s.clipMem[:])
	out, err := s.encode(frame)
	s.pcm = slices.Delete(s.pcm, 0, need)
	if err != nil {
		return nil, err
	}
	s.frames.Add(1)
	return out, nil
}

func (s *Stream) next() (Unit, error) {
	if s.end != nil {
		return Unit{}, s.end
	}
	select {
	case it := <-s.items:
		if it.err != nil {
			s.end = it.err
		}
		return it.unit, it.err
	default:
		return Unit{}, ErrBuffering
	}
}

func (s *Stream) remember(packet []byte) {
	if len(s.recent) == primePackets {
		s.recent = slices.Delete(s.recent, 0, 1)
	}
	s.recent = append(s.recent, packet)
}

// decode appends the audio of packet to s.pcm.
func (s *Stream) decode(packet []byte) error {
	if !s.warm {
		dec, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(SampleRate, Channels))
		if err != nil {
			return fmt.Errorf("creating opus decoder: %w", err)
		}
		s.dec, s.warm = dec, true
		if s.decBuf == nil {
			s.decBuf = make([]float32, 5760*Channels) // 120 ms, the longest packet
		}
		for _, p := range s.recent {
			_, _ = s.dec.Decode(p, s.decBuf) // only the decoder state matters
		}
		s.recent = s.recent[:0]
	}
	n, err := s.dec.Decode(packet, s.decBuf)
	if err != nil {
		return fmt.Errorf("decoding opus: %w", err)
	}
	s.pcm = append(s.pcm, s.decBuf[:n*Channels]...)
	return nil
}

func (s *Stream) encode(frame []float32) ([]byte, error) {
	if s.enc == nil {
		enc, err := gopus.NewEncoder(gopus.EncoderConfig{
			SampleRate: SampleRate, Channels: Channels, Application: gopus.ApplicationAudio,
		})
		if err == nil {
			err = enc.SetBitrate(opusBitrate)
		}
		if err != nil {
			return nil, fmt.Errorf("creating opus encoder: %w", err)
		}
		s.enc, s.encBuf = enc, make([]byte, 1500)
	}
	n, err := s.enc.Encode(frame, s.encBuf)
	if err != nil {
		return nil, fmt.Errorf("encoding opus: %w", err)
	}
	return slices.Clone(s.encBuf[:n]), nil
}
