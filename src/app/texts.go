package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"personalsync/identity"
	"personalsync/link"
)

// textsService answers the text messages that are on a phone. The extra data is a
// textsQuestion, and the answer a textsAnswer. The phone asks its own store each
// time, and the one who asks keeps nothing: such messages often have codes to
// log in somewhere. For the same reason it is not part of what a device may do
// that is allowed to make calls.
const textsService = "texts@personalsync.v1"

const (
	mostTexts     = 100 // in an answer
	mostTextBytes = 4 << 20
	textSide      = 1000 // points of a picture
	mostTextArt   = 1 << 20
)

// PhoneText is a text message on a phone.
type PhoneText struct {
	ID     string `json:"id"`
	Thread string `json:"thread"` // those with one number, usually
	Number string `json:"number"`
	Name   string `json:"name"` // from the contacts of the phone
	Time   int64  `json:"time"` // in ms
	Text   string `json:"text"`
	Mine   bool   `json:"mine"` // sent from the phone
	Failed bool   `json:"failed,omitempty"`
	Unread bool   `json:"unread,omitempty"`
	// Only with those that are more than text (MMS):
	Group    string   `json:"group,omitempty"`    // who else is in the thread, if there are several
	Pictures []string `json:"pictures,omitempty"` // to ask for with textsQuestion.Picture
	Files    []string `json:"files,omitempty"`    // names of what else is in it
}

type textsQuestion struct {
	Thread string `json:"thread"` // "" for the latest message of each
	Before int64  `json:"before"` // those until then, in ms; 0 for the latest
	// Picture, if set, asks only for that one.
	Picture string `json:"picture,omitempty"`
}

type textsAnswer struct {
	Error string      `json:"error,omitempty"`
	Texts []PhoneText `json:"texts"`
	// Picture is a JPEG file.
	Picture []byte `json:"picture,omitempty"`
}

// allowTexts lets a device read the text messages on this phone.
func (a *App) allowTexts(id string, yes bool) error {
	if err := a.trusted(id); err != nil {
		return err
	}
	if a.o.Texts == nil && yes {
		return errors.New("this device has no text messages")
	}
	err := a.change(func(r *rules) error { r.Texts = listed(r.Texts, id, yes); return nil })
	if d, perr := identity.ParseOnion(id); perr == nil && err == nil {
		a.wg.Go(func() { a.tellStatus(d) })
	}
	return err
}

func (a *App) allowsTexts(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.rules.Texts, id)
}

func (a *App) receiveTexts(l *link.Link, ch link.Channel, extra []byte) {
	answer := textsAnswer{Texts: []PhoneText{}}
	var q textsQuestion
	switch {
	case json.Unmarshal(extra, &q) != nil:
		answer.Error = "not understood"
	case a.o.Texts == nil:
		answer.Error = "that device has no text messages"
	case !a.allowsTexts(l.Peer.Onion()):
		answer.Error = "it has to be allowed on the phone first, in what it shows about this device"
	case q.Picture != "" && (a.o.TextPicture == nil || !textNumber(q.Picture)):
		answer.Error = "there is no such picture"
	case q.Picture != "":
		b, err := a.o.TextPicture(q.Picture)
		if err == nil {
			b, err = shrinkTo(b, textSide, mostTextArt)
		}
		if err != nil {
			a.log.Info("picture of a text message", "err", err)
			answer.Error = "the phone cannot show that picture"
		}
		answer.Picture = b
	default:
		a.log.Info("text messages read", "device", l.Peer.Fingerprint())
		list, err := a.o.Texts(q.Thread, q.Before, mostTexts)
		if err != nil {
			answer.Error = clean(err.Error(), 200, false)
		} else if len(list) > 0 {
			answer.Texts = list[:min(len(list), mostTexts)]
		}
	}
	json.NewEncoder(ch).Encode(answer)
}

// textNumber says whether it is a plain number, as Android has them.
func textNumber(s string) bool {
	_, err := strconv.ParseUint(s, 10, 63)
	return err == nil
}

// askTexts asks a phone.
func (a *App) askTexts(id string, q textsQuestion) (*textsAnswer, error) {
	if err := a.trusted(id); err != nil {
		return nil, err
	}
	d, _ := identity.ParseOnion(id)
	b, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	ch, err := a.node.Open(d, textsService, b)
	if errors.Is(err, link.ErrNotLinked) {
		return nil, fmt.Errorf("%s is not connected", DeviceName(a.Profile, d))
	}
	if err != nil {
		return nil, err
	}
	defer ch.Close()
	defer time.AfterFunc(time.Minute, func() { ch.Close() }).Stop()
	var answer textsAnswer
	if err := json.NewDecoder(io.LimitReader(ch, mostTextBytes)).Decode(&answer); err != nil {
		return nil, errors.New("no answer")
	}
	if answer.Error != "" {
		return nil, errors.New(clean(answer.Error, 200, false))
	}
	return &answer, nil
}

// textPicture fetches a picture of a message.
func (a *App) textPicture(id, picture string) ([]byte, error) {
	if !textNumber(picture) {
		return nil, errors.New("not understood")
	}
	answer, err := a.askTexts(id, textsQuestion{Picture: picture})
	if err != nil {
		return nil, err
	}
	if len(answer.Picture) == 0 { // or an older version on the phone
		return nil, errors.New("that picture is gone")
	}
	return shrinkTo(answer.Picture, textSide, mostTextArt)
}

// readTexts asks a phone for messages, the latest first.
func (a *App) readTexts(id, thread string, before int64) ([]PhoneText, error) {
	answer, err := a.askTexts(id, textsQuestion{Thread: thread, Before: before})
	if err != nil {
		return nil, err
	}
	out := answer.Texts[:min(len(answer.Texts), mostTexts)]
	for i := range out {
		t := &out[i]
		t.Number, t.Name, t.Text = clean(t.Number, 40, false), clean(t.Name, 100, false), clean(t.Text, 10_000, true)
		t.Group = clean(t.Group, 500, false)
		t.Files = t.Files[:min(len(t.Files), 20)]
		for j := range t.Files {
			t.Files[j] = clean(t.Files[j], 100, false)
		}
		t.Pictures = slices.DeleteFunc(t.Pictures[:min(len(t.Pictures), 20)], func(s string) bool { return !textNumber(s) })
	}
	if out == nil {
		out = []PhoneText{}
	}
	return out, nil
}
