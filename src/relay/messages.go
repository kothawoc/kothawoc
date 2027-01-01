// Package relay lets Syncthing reach the user's other devices by way of this
// application. To Syncthing it is a relay as described in
// https://docs.syncthing.net/specs/relay-v1.html, from which this was written. Two
// devices each have such a relay, for the programs on that device only, and what
// Syncthing sends goes through the link between them. Syncthing encrypts it once
// more, and checks by itself whom it talks to.
package relay

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	magic      = 0x9E79BC40
	maxMessage = 1 << 10
	headerSize = 12
)

// The messages.
const (
	ping = iota
	pong
	joinRelay
	joinSession
	response
	connect
	invitation
	full
)

// The codes in a response.
const (
	success    = 0
	notFound   = 1
	already    = 2
	unexpected = 100
)

var texts = map[uint32]string{success: "success", notFound: "not found", already: "already connected", unexpected: "unexpected message"}

var errMessage = errors.New("not a message of this protocol")

// ID is that of a Syncthing: the SHA-256 of its certificate.
type ID [32]byte

// opaque adds bytes as XDR has them: with the length in front, and filled up to
// four.
func opaque(b, data []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	b = append(b, data...)
	return append(b, make([]byte, -len(data)&3)...)
}

// take reads what opaque wrote.
func take(b []byte, most int) (data, rest []byte, err error) {
	if len(b) < 4 {
		return nil, nil, errMessage
	}
	n := binary.BigEndian.Uint32(b)
	if b = b[4:]; n > uint32(most) || len(b) < int(n+3)&^3 {
		return nil, nil, errMessage
	}
	return b[:n], b[int(n+3)&^3:], nil
}

func write(w io.Writer, kind uint32, body []byte) error {
	b := binary.BigEndian.AppendUint32(nil, magic)
	b = binary.BigEndian.AppendUint32(b, kind)
	b = binary.BigEndian.AppendUint32(b, uint32(len(body)))
	_, err := w.Write(append(b, body...))
	return err
}

// read takes no more from r than one message.
func read(r io.Reader) (kind uint32, body []byte, err error) {
	var h [headerSize]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[8:])
	if binary.BigEndian.Uint32(h[:]) != magic || n > maxMessage {
		return 0, nil, errMessage
	}
	body = make([]byte, n)
	_, err = io.ReadFull(r, body)
	return binary.BigEndian.Uint32(h[4:]), body, err
}

func respond(w io.Writer, code uint32) error {
	return write(w, response, opaque(binary.BigEndian.AppendUint32(nil, code), []byte(texts[code])))
}

// invite tells a Syncthing to connect again, with key, to talk to another one.
func invite(w io.Writer, from ID, key []byte, port int, server bool) error {
	b := opaque(opaque(nil, from[:]), key)
	b = opaque(b, nil) // the address: the one it used for this
	b = binary.BigEndian.AppendUint32(b, uint32(port))
	var s uint32
	if server {
		s = 1
	}
	return write(w, invitation, binary.BigEndian.AppendUint32(b, s))
}

func takeID(body []byte) (id ID, err error) {
	b, _, err := take(body, len(id))
	if err == nil && len(b) != len(id) {
		err = fmt.Errorf("%w: an ID of %d bytes", errMessage, len(b))
	}
	copy(id[:], b)
	return id, err
}
