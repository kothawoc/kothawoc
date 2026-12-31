package direct

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/pion/datachannel"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

// Settings say which servers help to find a path.
type Settings struct {
	// STUN servers as host:port. Without any, some are picked from the list.
	STUN []string `json:"stun,omitempty"`
	// A TURN server passes everything on if there is no direct path. There are no
	// open ones to rely on, so this is one the user has.
	TURN     string `json:"turn,omitempty"` // such as turn:example.org:3478?transport=udp
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	// OnlyTURN keeps the address of this device from the other one.
	OnlyTURN bool `json:"onlyTurn,omitempty"`
}

func (s Settings) config() (webrtc.Configuration, error) {
	c := webrtc.Configuration{}
	if s.TURN != "" {
		c.ICEServers = append(c.ICEServers, webrtc.ICEServer{URLs: []string{s.TURN}, Username: s.User, Credential: s.Password})
	}
	if s.OnlyTURN {
		if s.TURN == "" {
			return c, errors.New("no TURN server is set")
		}
		c.ICETransportPolicy = webrtc.ICETransportPolicyRelay
		return c, nil
	}
	l := s.STUN
	if len(l) == 0 {
		l = pick(asked)
	}
	for _, x := range l {
		c.ICEServers = append(c.ICEServers, webrtc.ICEServer{URLs: []string{"stun:" + x}})
	}
	return c, nil
}

// ErrNoPath is returned if the devices cannot reach each other directly.
var ErrNoPath = errors.New("no direct path")

// Check says what is wrong with the settings.
func (s Settings) Check() error {
	for _, x := range s.STUN {
		if host, port, err := net.SplitHostPort(x); err != nil || host == "" || port == "" {
			return fmt.Errorf("%q is not an address such as stun.example.org:3478", x)
		}
	}
	c, err := s.config()
	if err != nil {
		return err
	}
	pc, err := webrtc.NewPeerConnection(c)
	if err != nil {
		return fmt.Errorf("these servers cannot be used: %w", err)
	}
	return pc.Close()
}

// Patience is how long a path is looked for.
const Patience = 30 * time.Second

const (
	mostSignal     = 1 << 20 // bytes the other device may send meanwhile
	mostCandidates = 64
)

type signal struct {
	Description *webrtc.SessionDescription `json:"description,omitempty"`
	Candidate   *webrtc.ICECandidateInit   `json:"candidate,omitempty"`
}

// Connect makes a path. What is needed for that goes over ch, a channel of the
// link: as the link proves who is there, so do the keys that are swapped on it.
// One side offers and adds what it wants to send in setup; the other one can set
// in setup what is done with it. ch is closed when the path is there or was not
// found. The caller closes the connection.
func Connect(ctx context.Context, ch io.ReadWriteCloser, offer bool, s Settings, setup func(*webrtc.PeerConnection) error) (_ *webrtc.PeerConnection, err error) {
	return connect(ctx, ch, offer, s, false, setup)
}

func connect(ctx context.Context, ch io.ReadWriteCloser, offer bool, s Settings, stream bool, setup func(*webrtc.PeerConnection) error) (_ *webrtc.PeerConnection, err error) {
	defer ch.Close()
	ctx, cancel := context.WithTimeout(ctx, Patience)
	defer cancel()
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	pc, err := api(stream).NewPeerConnection(config)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			pc.Close()
		}
	}()
	defer context.AfterFunc(ctx, func() { ch.Close() })()

	var mu sync.Mutex
	out := json.NewEncoder(ch)
	send := func(x signal) error {
		mu.Lock()
		defer mu.Unlock()
		return out.Encode(x)
	}
	// Candidates may be found before the description is sent; they wait for it.
	described := make(chan struct{})
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		x := c.ToJSON()
		go func() {
			select {
			case <-described:
				send(signal{Candidate: &x})
			case <-ctx.Done():
			}
		}()
	})
	done := make(chan error, 1)
	tell := func(err error) {
		select {
		case done <- err:
		default:
		}
	}
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateConnected:
			tell(nil)
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			tell(ErrNoPath)
		}
	})
	if err := setup(pc); err != nil {
		return nil, err
	}
	describe := func(d webrtc.SessionDescription, err error) error {
		if err != nil {
			return err
		}
		if err := pc.SetLocalDescription(d); err != nil {
			return err
		}
		if err := send(signal{Description: &d}); err != nil {
			return err
		}
		close(described)
		return nil
	}
	if offer {
		if err := describe(pc.CreateOffer(nil)); err != nil {
			return nil, err
		}
	}
	go func() {
		if err := listen(pc, ch, offer, describe); err != nil {
			tell(err)
		}
	}()
	select {
	case err = <-done:
	case <-ctx.Done():
		err = ctx.Err()
		if errors.Is(err, context.DeadlineExceeded) {
			err = ErrNoPath
		}
	}
	if err != nil {
		return nil, err
	}
	return pc, nil
}

// listen takes what the other device says. The end of the channel is no error, as
// the other device may see the path a little earlier.
func listen(pc *webrtc.PeerConnection, ch io.Reader, offer bool, describe func(webrtc.SessionDescription, error) error) error {
	in := json.NewDecoder(io.LimitReader(ch, mostSignal))
	var early []webrtc.ICECandidateInit
	known, n := false, 0
	for {
		var x signal
		if in.Decode(&x) != nil {
			if !known {
				return ErrNoPath
			}
			return nil
		}
		if d := x.Description; d != nil {
			want := webrtc.SDPTypeOffer
			if offer {
				want = webrtc.SDPTypeAnswer
			}
			if known || d.Type != want {
				return errors.New("unexpected description")
			}
			known = true
			if err := pc.SetRemoteDescription(*d); err != nil {
				return fmt.Errorf("bad description: %w", err)
			}
			if !offer {
				if err := describe(pc.CreateAnswer(nil)); err != nil {
					return err
				}
			}
			for _, c := range early {
				pc.AddICECandidate(c)
			}
			early = nil
		}
		if x.Candidate != nil {
			if n++; n > mostCandidates {
				return errors.New("too many addresses")
			}
			if known {
				pc.AddICECandidate(*x.Candidate) // one that is not understood does no harm
			} else {
				early = append(early, *x.Candidate)
			}
		}
	}
}

func api(stream bool) *webrtc.API {
	var e webrtc.SettingEngine
	if stream {
		e.DetachDataChannels()
		// Otherwise everything written would wait here, and look like a fast line.
		e.EnableDataChannelBlockWrite(true)
	}
	// Nothing is asked or answered by name on the local network.
	e.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	return webrtc.NewAPI(webrtc.WithSettingEngine(e))
}

// Stream is a path that carries bytes in order.
type Stream struct {
	pc *webrtc.PeerConnection
	c  datachannel.ReadWriteCloser
	r  *bufio.Reader
}

const mostMessage = 16 << 10 // that every implementation takes

// Dial makes a path like Connect, and a stream on it.
func Dial(ctx context.Context, ch io.ReadWriteCloser, offer bool, s Settings) (*Stream, error) {
	open := make(chan datachannel.ReadWriteCloser, 1)
	use := func(d *webrtc.DataChannel) {
		d.OnOpen(func() {
			if c, err := d.Detach(); err == nil {
				select {
				case open <- c:
				default:
					c.Close() // only one is wanted
				}
			}
		})
	}
	pc, err := connect(ctx, ch, offer, s, true, func(pc *webrtc.PeerConnection) error {
		if !offer {
			pc.OnDataChannel(use)
			return nil
		}
		d, err := pc.CreateDataChannel("stream", nil)
		if err == nil {
			use(d)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	select {
	case c := <-open:
		return &Stream{pc, c, bufio.NewReaderSize(c, 1<<16)}, nil // a message has to fit
	case <-ctx.Done():
		err = ctx.Err()
	case <-time.After(10 * time.Second):
		err = ErrNoPath
	}
	pc.Close()
	return nil, err
}

func (s *Stream) Read(b []byte) (int, error) { return s.r.Read(b) }

func (s *Stream) Write(b []byte) (n int, err error) {
	for len(b) > 0 {
		m, err := s.c.Write(b[:min(len(b), mostMessage)])
		n += m
		if err != nil {
			return n, err
		}
		b = b[m:]
	}
	return n, nil
}

// Close ends the path. What has not arrived yet is lost.
func (s *Stream) Close() error { return errors.Join(s.c.Close(), s.pc.Close()) }

// Way is as below.
func (s *Stream) Way() string { return Way(s.pc) }

// Way tells how a connection goes: "network" within the local network, "direct",
// or "relay" through a TURN server.
func Way(pc *webrtc.PeerConnection) string {
	t := pc.SCTP()
	if t == nil || t.Transport() == nil || t.Transport().ICETransport() == nil {
		return ""
	}
	p, err := t.Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || p == nil {
		return ""
	}
	switch {
	case p.Local.Typ == webrtc.ICECandidateTypeRelay || p.Remote.Typ == webrtc.ICECandidateTypeRelay:
		return "relay"
	case p.Local.Typ == webrtc.ICECandidateTypeHost && p.Remote.Typ == webrtc.ICECandidateTypeHost:
		return "network"
	}
	return "direct"
}
