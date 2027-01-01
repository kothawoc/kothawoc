// Package delta finds what has changed in a file whose older version is somewhere
// else, in the way of rsync.
//
// The one who has the old version sends a signature: two sums of each of its blocks.
// The one who has the new version looks for these blocks in it, at any place, and sends
// their numbers, and the bytes in between. The sums are not a protection: the result
// has to be compared with the hash of the whole file.
package delta

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
)

const (
	leastBlock = 4 << 10
	mostBlock  = 1 << 20
	mostBlocks = 1 << 22
	mostRun    = 64 << 10 // bytes sent as they are, at once
	strongSize = 12
)

type sums struct {
	weak   uint32
	strong [strongSize]byte
}

// Signature describes the old version.
type Signature struct {
	block  int
	size   int64
	blocks []sums // the last one may be short
}

func strong(b []byte) (s [strongSize]byte) {
	h := sha256.Sum256(b)
	copy(s[:], h[:])
	return s
}

// rolling is a sum that can go on by a byte without reading all again.
type rolling struct{ a, b, n uint32 }

func roll(p []byte) (r rolling) {
	for _, c := range p {
		r.a += uint32(c)
		r.b += r.a
	}
	r.n = uint32(len(p))
	return r
}

func (r *rolling) next(out, in byte) {
	r.a += uint32(in) - uint32(out)
	r.b += r.a - r.n*uint32(out)
}

func (r *rolling) sum() uint32 { return r.a&0xffff | r.b<<16 }

// Sign reads the old version.
func Sign(old io.Reader, size int64) (*Signature, error) {
	s := &Signature{size: size, block: min(mostBlock, max(leastBlock, int(math.Sqrt(float64(size)))&^1023))}
	b := make([]byte, s.block)
	for in := bufio.NewReaderSize(old, 256<<10); ; {
		n, err := io.ReadFull(in, b)
		if n > 0 {
			r := roll(b[:n])
			s.blocks = append(s.blocks, sums{r.sum(), strong(b[:n])})
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		} else if err != nil {
			return nil, err
		}
	}
	if len(s.blocks) != s.count() || len(s.blocks) > mostBlocks {
		return nil, errors.New("the file has changed, or is too large")
	}
	return s, nil
}

func (s *Signature) count() int { return int((s.size + int64(s.block) - 1) / int64(s.block)) }

// last is the length of the last block, if it is short, or else 0.
func (s *Signature) last() int { return int(s.size % int64(s.block)) }

// WriteTo sends it.
func (s *Signature) Send(w io.Writer) error {
	b := binary.BigEndian.AppendUint32(nil, uint32(s.block))
	b = binary.BigEndian.AppendUint64(b, uint64(s.size))
	for _, x := range s.blocks {
		b = append(binary.BigEndian.AppendUint32(b, x.weak), x.strong[:]...)
	}
	_, err := w.Write(b)
	return err
}

// Receive reads what Send has written.
func Receive(r io.Reader) (*Signature, error) {
	in := bufio.NewReader(r)
	var head [12]byte
	if _, err := io.ReadFull(in, head[:]); err != nil {
		return nil, err
	}
	s := &Signature{block: int(binary.BigEndian.Uint32(head[:])), size: int64(binary.BigEndian.Uint64(head[4:]))}
	if s.block < leastBlock || s.block > mostBlock || s.size < 0 || s.size > int64(s.block)*mostBlocks {
		return nil, errors.New("bad signature")
	}
	for range s.count() {
		var b [4 + strongSize]byte
		if _, err := io.ReadFull(in, b[:]); err != nil {
			return nil, err
		}
		x := sums{weak: binary.BigEndian.Uint32(b[:])}
		copy(x.strong[:], b[4:])
		s.blocks = append(s.blocks, x)
	}
	return s, nil
}

// What a delta consists of.
const (
	opCopy  = 'c' // number of the first block, and how many
	opBytes = 'b' // how many, and these
	opEnd   = 'e'
)

type writer struct {
	out          *bufio.Writer
	first, count int // blocks to copy that were not written yet
	err          error
}

func (w *writer) op(kind byte, n ...int) {
	b := []byte{kind}
	for _, x := range n {
		b = binary.AppendUvarint(b, uint64(x))
	}
	if _, err := w.out.Write(b); err != nil {
		w.err = err
	}
}

func (w *writer) flush() {
	if w.count > 0 {
		w.op(opCopy, w.first, w.count)
		w.count = 0
	}
}

func (w *writer) copy(block int) {
	if w.count > 0 && block == w.first+w.count {
		w.count++
		return
	}
	w.flush()
	w.first, w.count = block, 1
}

func (w *writer) bytes(b []byte) {
	for part := range slices.Chunk(b, mostRun) {
		w.flush()
		w.op(opBytes, len(part))
		if _, err := w.out.Write(part); err != nil {
			w.err = err
		}
	}
}

// Diff writes how to make the new version from the old one.
func Diff(new io.Reader, s *Signature, to io.Writer) error {
	w := &writer{out: bufio.NewWriterSize(to, 32<<10)}
	full := len(s.blocks)
	if s.last() > 0 {
		full--
	}
	index, maybe := map[uint32][]int{}, make([]bool, 1<<16)
	for i, x := range s.blocks[:full] {
		// The same content again needs no second entry.
		if !slices.ContainsFunc(index[x.weak], func(j int) bool { return s.blocks[j].strong == x.strong }) && len(index[x.weak]) < 16 {
			index[x.weak] = append(index[x.weak], i)
			maybe[uint16(x.weak^x.weak>>16)] = true
		}
	}
	find := func(weak uint32, b []byte) int {
		if !maybe[uint16(weak^weak>>16)] {
			return -1
		}
		list := index[weak]
		if len(list) == 0 {
			return -1
		}
		h := strong(b)
		// The one after the last makes the answer shorter.
		if n := w.first + w.count; w.count > 0 && n < full && s.blocks[n] == (sums{weak, h}) {
			return n
		}
		for _, i := range list {
			if s.blocks[i].strong == h {
				return i
			}
		}
		return -1
	}

	buf := make([]byte, 0, max(4*s.block, 512<<10))
	sent, pos, eof := 0, 0, false // up to sent all is written; pos is where a block may begin
	var sum rolling
	fresh := true
	for w.err == nil {
		if len(buf)-pos <= s.block && !eof {
			w.bytes(buf[sent:pos])
			n := copy(buf[:cap(buf)], buf[pos:])
			sent, pos = 0, 0
			m, err := io.ReadFull(new, buf[n:cap(buf)])
			buf = buf[:n+m]
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				eof = true
			} else if err != nil {
				return err
			}
		}
		if len(buf)-pos < s.block {
			break // the end
		}
		window := buf[pos : pos+s.block]
		if fresh {
			sum, fresh = roll(window), false
		}
		if i := find(sum.sum(), window); i >= 0 {
			w.bytes(buf[sent:pos])
			w.copy(i)
			pos += s.block
			sent, fresh = pos, true
			continue
		}
		if pos+s.block < len(buf) {
			sum.next(buf[pos], buf[pos+s.block])
		}
		pos++
	}
	rest := buf[sent:]
	if l := s.last(); l > 0 && len(rest) >= l && strong(rest[len(rest)-l:]) == s.blocks[full].strong {
		w.bytes(rest[:len(rest)-l])
		w.copy(full)
	} else {
		w.bytes(rest)
	}
	w.flush()
	w.op(opEnd)
	return errors.Join(w.err, w.out.Flush())
}

// Patched reads the new version, made from the old one and a delta. If the delta is not
// complete, that ends with an error.
type Patched struct {
	old   io.ReaderAt
	in    *bufio.Reader
	s     *Signature
	kind  byte
	left  int64 // of the present part
	at    int64 // in the old version
	Ended bool
}

func Patch(old io.ReaderAt, s *Signature, in io.Reader) *Patched {
	return &Patched{old: old, s: s, in: bufio.NewReaderSize(in, 32<<10)}
}

var errBad = errors.New("bad delta")

func (p *Patched) Read(b []byte) (int, error) {
	for p.left == 0 {
		if p.Ended {
			return 0, io.EOF
		}
		if err := p.next(); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
	}
	b = b[:min(int64(len(b)), p.left)]
	var n int
	var err error
	if p.kind == opCopy {
		n, err = p.old.ReadAt(b, p.at)
		p.at += int64(n)
	} else {
		n, err = p.in.Read(b)
	}
	p.left -= int64(n)
	if n > 0 {
		err = nil
	} else if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (p *Patched) next() (err error) {
	if p.kind, err = p.in.ReadByte(); err != nil {
		return err
	}
	num := func() int64 {
		n, e := binary.ReadUvarint(p.in)
		if e != nil || n > mostBlocks {
			err = errors.Join(err, e)
			if e == nil {
				err = errBad
			}
			return 0
		}
		return int64(n)
	}
	switch p.kind {
	case opEnd:
		p.Ended = true
	case opBytes:
		p.left = num()
	case opCopy:
		first, count := num(), num()
		if err == nil && (count == 0 || first+count > int64(len(p.s.blocks))) {
			return errBad
		}
		p.at = first * int64(p.s.block)
		p.left = min(count*int64(p.s.block), p.s.size-p.at)
	default:
		return errBad
	}
	return err
}
