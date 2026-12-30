package ldap

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"

	ber "github.com/go-asn1-ber/asn1-ber"
)

// Large requests are decoded a few at a time. Small ones do not wait for a slot.
const smallRequest = 4096

var decodeSlots = make(chan struct{}, runtime.GOMAXPROCS(0))

// readRequest reads one LDAP message. It receives the whole message before it
// decodes any of it.
func readRequest(r io.Reader, limit int64, setting string) (*ber.Packet, error) {
	var header [10]byte // tag, first length byte, up to 8 more length bytes
	if _, err := io.ReadFull(r, header[:2]); err != nil {
		return nil, err
	}
	if header[0] != byte(ber.ClassUniversal)|byte(ber.TypeConstructed)|byte(ber.TagSequence) {
		return nil, errors.New("not an LDAP message")
	}

	headerSize, length := 2, uint64(header[1])
	if header[1] >= 0x80 {
		// RFC 4511 5.1 allows the definite form of length encoding only.
		n := int(header[1] & 0x7f)
		if n == 0 || n > 8 {
			return nil, errors.New("invalid LDAP message length")
		}
		if _, err := io.ReadFull(r, header[2:2+n]); err != nil {
			return nil, err
		}
		headerSize, length = 2+n, 0
		for _, b := range header[2:headerSize] {
			length = length<<8 | uint64(b)
		}
	}
	if limit > 0 && length > uint64(limit) {
		return nil, fmt.Errorf("request of %d bytes exceeds %s (%d)", length, setting, limit)
	}
	if length > math.MaxInt32 {
		return nil, fmt.Errorf("request of %d bytes is too large", length)
	}

	// The buffer grows with what arrives, not with what the header claims.
	var message bytes.Buffer
	message.Write(header[:headerSize])
	if _, err := io.CopyN(&message, r, int64(length)); err != nil {
		return nil, err
	}

	if err := checkNesting(message.Bytes()); err != nil {
		return nil, err
	}
	defer waitToDecode(message.Len())()
	return ber.ReadPacket(&message)
}

// checkNesting limits the total size of all the elements that contain others.
// Ordinary filters stay far below the limit, even with hundreds of levels.
func checkNesting(data []byte) error {
	budget := 8*len(data) + 32<<20
	return spendNesting(data, &budget)
}

func spendNesting(data []byte, budget *int) error {
	for len(data) > 0 {
		constructed := data[0]&byte(ber.TypeConstructed) != 0
		pos := 1
		if data[0]&0x1f == 0x1f { // the tag number continues in the next bytes
			for pos < len(data) && data[pos]&0x80 != 0 {
				pos++
			}
			pos++
		}
		if pos >= len(data) {
			return errors.New("truncated element")
		}
		length := uint64(data[pos])
		pos++
		if length >= 0x80 {
			n := int(length & 0x7f)
			if n == 0 || n > 8 || n > len(data)-pos {
				return errors.New("invalid element length")
			}
			length = 0
			for _, b := range data[pos : pos+n] {
				length = length<<8 | uint64(b)
			}
			pos += n
		}
		if length > uint64(len(data)-pos) {
			return errors.New("element is longer than its container")
		}
		end := pos + int(length)
		if constructed {
			if *budget -= int(length); *budget < 0 {
				return errors.New("request is too large for its nesting")
			}
			if err := spendNesting(data[pos:end], budget); err != nil {
				return err
			}
		}
		data = data[end:]
	}
	return nil
}

// waitToDecode waits until size bytes may be decoded. The caller calls the
// function it returns once they are.
func waitToDecode(size int) (done func()) {
	if size <= smallRequest {
		return func() {}
	}
	decodeSlots <- struct{}{}
	return func() { <-decodeSlots }
}
