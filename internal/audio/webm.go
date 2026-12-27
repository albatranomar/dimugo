package audio

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// EBML element IDs used by WebM audio files.
const (
	idSegment     = 0x18538067
	idCluster     = 0x1F43B675
	idBlockGroup  = 0xA0
	idBlock       = 0xA1
	idSimpleBlock = 0xA3
	idTracks      = 0x1654AE6B
	idTrackEntry  = 0xAE
	idTrackNumber = 0xD7
	idCodecID     = 0x86
	idInfo        = 0x1549A966
	idTimeScale   = 0x2AD7B1
	idClusterTime = 0xE7
	idCues        = 0x1C53BB6B
	idCuePoint    = 0xBB
	idCueTime     = 0xB3
	idCuePosition = 0xB7
	idCueCluster  = 0xF1
)

// maxElement bounds the elements that are read into memory.
const maxElement = 1 << 20

var errNoOpusTrack = errors.New("webm: no opus track")

// WebM reads the Opus packets of a WebM file.
type WebM struct {
	mu     sync.Mutex // guards rc and closed, for Close
	rc     io.ReadCloser
	closed bool

	r   *bufio.Reader
	off int64 // file offset of r

	// To start later than the beginning. reopen is nil once it is not needed.
	start    time.Duration
	reopen   func(offset int64) io.ReadCloser
	segment  int64 // offset of the segment's content, which cues count from
	cueTime  uint64
	jump     int64  // offset of the last cluster that begins by start
	scale    uint64 // nanoseconds per tick
	clusterT uint64 // ticks

	entryNumber uint64 // of the TrackEntry being read
	entryOpus   bool
	track       uint64 // the chosen Opus track, 0 until found
}

// NewWebM returns a Source for the first Opus track in rc and takes ownership of rc.
func NewWebM(rc io.ReadCloser) *WebM {
	return NewWebMAt(rc, 0, nil)
}

// NewWebMAt is like NewWebM, but skips to start. If the file has an index, it
// calls reopen to continue at another offset instead of reading up to start.
func NewWebMAt(rc io.ReadCloser, start time.Duration, reopen func(offset int64) io.ReadCloser) *WebM {
	if start <= 0 {
		reopen = nil
	}
	return &WebM{rc: rc, r: bufio.NewReaderSize(rc, 32<<10), start: start, reopen: reopen, scale: 1_000_000}
}

// Close closes the underlying reader.
func (w *WebM) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	return w.rc.Close()
}

// seek continues reading at offset. It is called at most once.
func (w *WebM) seek(offset int64) {
	rc := w.reopen(offset)
	w.reopen = nil
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rc.Close()
	w.rc = rc
	if w.closed {
		rc.Close()
	}
	w.r.Reset(rc)
	w.off = offset
}

// Read returns the next Opus packet.
func (w *WebM) Read() (Unit, error) {
	for {
		at := w.off
		id, _, err := w.vint(4, true)
		if err != nil {
			return Unit{}, err // io.EOF here is a clean end
		}
		size, unknown, err := w.vint(8, false)
		if err != nil {
			return Unit{}, noEOF(err)
		}

		switch id {
		case idSegment:
			w.segment = w.off
			continue
		case idCluster:
			// The index, if any, has been read by now.
			if w.reopen != nil && w.jump > at {
				w.seek(w.jump)
			}
			w.reopen = nil
			continue
		case idBlockGroup, idTracks, idInfo, idCues, idCuePoint, idCuePosition:
			continue // descend into the children
		case idTrackEntry:
			w.entryNumber, w.entryOpus = 0, false
			continue
		}
		if unknown {
			return Unit{}, fmt.Errorf("webm: element %#x has no size", id)
		}

		switch id {
		case idTrackNumber, idCodecID, idBlock, idSimpleBlock, idTimeScale, idClusterTime, idCueTime, idCueCluster:
		default:
			n, err := io.CopyN(io.Discard, w.r, int64(size))
			w.off += n
			if err != nil {
				return Unit{}, noEOF(err)
			}
			continue
		}

		if size > maxElement {
			return Unit{}, fmt.Errorf("webm: element %#x is too large (%d bytes)", id, size)
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(w.r, data); err != nil {
			return Unit{}, noEOF(err)
		}
		w.off += int64(size)

		switch id {
		case idTrackNumber:
			w.entryNumber = number(data)
			w.chooseTrack()
		case idTimeScale:
			w.scale = number(data)
		case idClusterTime:
			w.clusterT = number(data)
		case idCueTime:
			w.cueTime = number(data)
		case idCueCluster:
			if w.time(w.cueTime) <= w.start {
				w.jump = w.segment + int64(number(data))
			}
		case idCodecID:
			w.entryOpus = string(data) == "A_OPUS"
			w.chooseTrack()
		default:
			packet, err := w.block(data)
			if err != nil {
				return Unit{}, err
			}
			if packet != nil {
				return Unit{Opus: packet}, nil
			}
		}
	}
}

func (w *WebM) chooseTrack() {
	if w.track == 0 && w.entryOpus {
		w.track = w.entryNumber
	}
}

// block returns the packet in a (Simple)Block, or nil if it is for another track.
func (w *WebM) block(data []byte) ([]byte, error) {
	if w.track == 0 {
		return nil, errNoOpusTrack
	}
	track, n := parseVint(data)
	if n == 0 || len(data) < n+3 {
		return nil, errors.New("webm: malformed block")
	}
	if track != w.track {
		return nil, nil
	}
	if flags := data[n+2]; flags&0x06 != 0 {
		return nil, errors.New("webm: laced blocks are not supported")
	}
	if len(data) == n+3 {
		return nil, nil
	}
	ticks := int64(w.clusterT) + int64(int16(binary.BigEndian.Uint16(data[n:])))
	if w.time(uint64(max(ticks, 0))) < w.start {
		return nil, nil
	}
	return data[n+3:], nil
}

func (w *WebM) time(ticks uint64) time.Duration { return time.Duration(ticks * w.scale) }

func number(data []byte) (n uint64) {
	for _, b := range data {
		n = n<<8 | uint64(b)
	}
	return n
}

// vint reads a variable-length integer of at most maxLen bytes. IDs keep their
// length marker. unknown reports the reserved "size not known" value.
func (w *WebM) vint(maxLen int, keepMarker bool) (v uint64, unknown bool, err error) {
	first, err := w.r.ReadByte()
	if err != nil {
		return 0, false, err
	}
	w.off++
	n := vintLen(first)
	if n == 0 || n > maxLen {
		return 0, false, fmt.Errorf("webm: invalid integer prefix %#x", first)
	}
	v = uint64(first)
	if !keepMarker {
		v &= 1<<(8-n) - 1
	}
	for range n - 1 {
		b, err := w.r.ReadByte()
		if err != nil {
			return 0, false, noEOF(err)
		}
		w.off++
		v = v<<8 | uint64(b)
	}
	return v, !keepMarker && v == 1<<(7*n)-1, nil
}

func vintLen(first byte) int {
	for n := 1; n <= 8; n++ {
		if first&(0x80>>(n-1)) != 0 {
			return n
		}
	}
	return 0
}

func parseVint(b []byte) (v uint64, n int) {
	if len(b) == 0 {
		return 0, 0
	}
	n = vintLen(b[0])
	if n == 0 || len(b) < n {
		return 0, 0
	}
	v = uint64(b[0]) & (1<<(8-n) - 1)
	for _, c := range b[1:n] {
		v = v<<8 | uint64(c)
	}
	return v, n
}

func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
