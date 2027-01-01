// Package pairing makes two devices trust each other. One shows a code, as a
// QR code or text, and the other reads it.
package pairing

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"

	"personalsync/identity"
	"personalsync/profile"
)

// Code is what the QR code holds.
type Code struct {
	ID     identity.ID      // of the device that shows it
	Secret [16]byte         // used once
	Addrs  []netip.AddrPort // on the local network; saves waiting for Tor
	// Friend means that it is for another person, who then becomes a contact and
	// not one of the user's own devices.
	Friend bool
}

const (
	prefix       = "KOTHAWOC:1:"
	friendPrefix = "KOTHAWOC:FRIEND1:"
)

var enc = base32.StdEncoding.WithPadding(base32.NoPadding)

// New makes a code for this device.
func New(self identity.ID, addrs []netip.AddrPort) Code {
	c := Code{ID: self, Addrs: addrs}
	rand.Read(c.Secret[:])
	return c
}

// String only uses characters that QR codes store compactly.
func (c Code) String() string {
	s := prefix
	if c.Friend {
		s = friendPrefix
	}
	s += strings.ToUpper(strings.TrimSuffix(c.ID.Onion(), ".onion")) + ":" + enc.EncodeToString(c.Secret[:])
	for _, a := range c.Addrs {
		if b, err := a.MarshalBinary(); err == nil {
			s += ":" + enc.EncodeToString(b)
		}
	}
	return s
}

// Parse reads what String made. White space and case do not matter.
func Parse(s string) (Code, error) {
	var c Code
	bad := errors.New("this is not a pairing code")
	s = strings.ToUpper(strings.Join(strings.Fields(s), ""))
	if rest, old := strings.CutPrefix(s, "PERSONALSYNC:"); old { // its earlier name
		s = "KOTHAWOC:" + rest
	}
	s, ok := strings.CutPrefix(s, prefix)
	if !ok {
		s, ok = strings.CutPrefix(s, friendPrefix)
		c.Friend = ok
	}
	if !ok || len(s) > 2000 {
		if strings.HasPrefix(s, "KOTHAWOC:") {
			return c, errors.New("this pairing code is for a newer version")
		}
		return c, bad
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 {
		return c, bad
	}
	var err error
	if c.ID, err = identity.ParseOnion(parts[0] + ".onion"); err != nil {
		return c, errors.New("the pairing code is damaged or not complete")
	}
	b, err := enc.DecodeString(parts[1])
	if err != nil || len(b) != len(c.Secret) {
		return c, errors.New("the pairing code is damaged or not complete")
	}
	copy(c.Secret[:], b)
	for _, p := range parts[2:] {
		var a netip.AddrPort
		if b, err := enc.DecodeString(p); err == nil && a.UnmarshalBinary(b) == nil {
			c.Addrs = append(c.Addrs, a)
		}
	}
	return c, nil
}

// Info is what the devices tell each other.
type Info struct {
	Name string `json:"name"`
	// Others is how many more devices are in its group.
	Others int `json:"others"`
	// Card is for friends: who they are. It has not been checked.
	Card json.RawMessage `json:"card,omitempty"`
}

// Side is one device's end.
type Side struct {
	Self, Peer identity.ID
	Secret     [16]byte
	Me         Info
	// Friend has to be the same as in the code. Both users are then always asked.
	Friend bool
	// Merge asks the user whether to join two groups that both have several
	// devices. Everything is then shared between all of them. It must stop when
	// ctx ends.
	Merge func(ctx context.Context, them Info) bool
	// Met, if set, is called when the other device has proved that it knows the
	// secret.
	Met func(them Info)
	// Trust records the other device.
	Trust func(them Info) error
}

var (
	// ErrWrongCode means that the other device does not know the secret.
	ErrWrongCode = errors.New("the pairing code is wrong or was used before")
	// ErrDeclined means that a user did not want to join two groups.
	ErrDeclined = errors.New("not connected: it was declined")
)

type message struct {
	Proof []byte `json:"proof,omitempty"`
	Info  *Info  `json:"info,omitempty"`
	OK    bool   `json:"ok,omitempty"`
	Error string `json:"error,omitempty"`
}

// proof shows knowledge of the secret, for use between these two devices only.
// Both have proved their keys already.
func (s *Side) proof(who string, shows, reads identity.ID) []byte {
	m := hmac.New(sha256.New, s.Secret[:])
	what := "pairing"
	if s.Friend {
		what = "friends"
	}
	fmt.Fprintf(m, "personalsync %s v1 %s ", what, who)
	m.Write(shows[:])
	m.Write(reads[:])
	return m.Sum(nil)
}

// The exchange:
//
//	reading -> showing   proof, info
//	showing -> reading   proof, info
//	reading -> showing   whether the user agrees, if there was a question
//	showing -> reading   likewise, after it has recorded the other device

// Read is for the device that read the code.
func (s *Side) Read(ctx context.Context, ch io.ReadWriteCloser) (Info, error) {
	return s.run(ctx, ch, func(in *json.Decoder, out *json.Encoder) (Info, error) {
		if err := out.Encode(message{Proof: s.proof("reads", s.Peer, s.Self), Info: &s.Me}); err != nil {
			return Info{}, err
		}
		them, err := s.meet(in, s.proof("shows", s.Peer, s.Self))
		if err != nil {
			return them, err
		}
		ok, theirs := s.agree(ctx, them, in, out, true)
		if !ok || !theirs {
			return them, ErrDeclined
		}
		return them, s.Trust(them)
	})
}

// Show is for the device that shows the code.
func (s *Side) Show(ctx context.Context, ch io.ReadWriteCloser) (Info, error) {
	return s.run(ctx, ch, func(in *json.Decoder, out *json.Encoder) (Info, error) {
		them, err := s.meet(in, s.proof("reads", s.Self, s.Peer))
		if err != nil {
			out.Encode(message{Error: err.Error()})
			return them, err
		}
		if err := out.Encode(message{Proof: s.proof("shows", s.Self, s.Peer), Info: &s.Me}); err != nil {
			return them, err
		}
		ok, theirs := s.agree(ctx, them, in, out, false)
		if !ok || !theirs {
			out.Encode(message{})
			return them, ErrDeclined
		}
		if err := s.Trust(them); err != nil {
			out.Encode(message{Error: "the other device could not save this one"})
			return them, err
		}
		return them, out.Encode(message{OK: true})
	})
}

func (s *Side) run(ctx context.Context, ch io.ReadWriteCloser, f func(*json.Decoder, *json.Encoder) (Info, error)) (Info, error) {
	defer context.AfterFunc(ctx, func() { ch.Close() })()
	them, err := f(json.NewDecoder(io.LimitReader(ch, 1<<16)), json.NewEncoder(ch))
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return them, err
}

func (s *Side) meet(in *json.Decoder, want []byte) (Info, error) {
	var m message
	if err := in.Decode(&m); err != nil {
		return Info{}, fmt.Errorf("the other device stopped: %w", err)
	}
	if m.Info == nil || !hmac.Equal(m.Proof, want) {
		return Info{}, ErrWrongCode
	}
	them := Info{Name: profile.CleanName(m.Info.Name), Others: max(m.Info.Others, 0), Card: m.Info.Card}
	if them.Name == "" {
		them.Name = "device"
	}
	if s.Met != nil {
		s.Met(them)
	}
	return them, nil
}

// agree asks both users if that is needed. If the other one declines, this one
// is not asked any longer.
func (s *Side) agree(ctx context.Context, them Info, in *json.Decoder, out *json.Encoder, first bool) (mine, theirs bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answer := make(chan bool, 1)
	go func() {
		var m message
		ok := in.Decode(&m) == nil && m.OK
		if !ok {
			cancel()
		}
		answer <- ok
	}()
	mine = true
	if s.Friend || them.Others > 0 && s.Me.Others > 0 {
		mine = s.Merge != nil && s.Merge(ctx, them)
	}
	if first {
		if out.Encode(message{OK: mine}) != nil {
			return false, false
		}
	}
	if !mine {
		return false, false
	}
	return true, <-answer
}
