package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime"
	netmail "net/mail"
	"slices"
	"strings"
	"time"

	"personalsync/chat"
	"personalsync/dav"
	"personalsync/disk"
	"personalsync/identity"
	"personalsync/ldap"
	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/mail/fetch"
	"personalsync/mail/moxserver"
	"personalsync/mail/send"
	"personalsync/mail/sign"
	"personalsync/nntp"
	"personalsync/phone"
	"personalsync/remote"
	"personalsync/sound"
	"personalsync/xmpp"
)

// Service is something that programs on this device can connect to.
type Service struct {
	Name    string `json:"name"`
	Addr    string `json:"addr"`
	TLS     string `json:"tls,omitempty"`
	Problem string `json:"problem,omitempty"`
	// TLSProblem is why there is none, if it is switched on.
	TLSProblem string `json:"tlsProblem,omitempty"`
}

// TorState is how far Tor has got.
type TorState struct {
	Ready   bool   `json:"ready"`
	Percent int    `json:"percent"`
	Text    string `json:"text,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// Device is a trusted one.
type Device struct {
	ID          string          `json:"id"` // its onion address
	Name        string          `json:"name"`
	Fingerprint string          `json:"fingerprint"`
	Via         []string        `json:"via"` // how it is linked now, if it is
	Muted       bool            `json:"muted"`
	Clipboard   bool            `json:"clipboard"`  // shared with it automatically, once it is on there too
	ClipThere   bool            `json:"clipThere"`  // it is on there
	AsksClip    bool            `json:"asksClip"`   // it waits for an answer whether to
	MayControl  bool            `json:"mayControl"` // this device
	Side        string          `json:"side"`       // of this screen, if the mouse can go there
	MayMirror   bool            `json:"mayMirror"`  // it may see the notifications of this phone
	Mirrors     bool            `json:"mirrors"`    // that phone shows its notifications here
	Notes       []AppNote       `json:"notes"`      // these, the latest first
	Battery     *Battery        `json:"battery,omitempty"`
	CanRing     bool            `json:"canRing"`
	MayRun      bool            `json:"mayRun"`   // it may run the commands here
	Commands    []string        `json:"commands"` // that this device may run there
	MaySound    bool            `json:"maySound"` // it may play the sound of this device
	HasSound    bool            `json:"hasSound"`
	HasSpeaker  bool            `json:"hasSpeaker"`
	HasScreen   bool            `json:"hasScreen"`             // that can be seen from here
	HasHands    bool            `json:"hasHands"`              // it can be controlled with a mouse and keyboard
	TakesCamera bool            `json:"takesCamera,omitempty"` // it can offer the camera of this one to its programs
	IsCamera    bool            `json:"isCamera,omitempty"`    // its camera is one here
	Touch       bool            `json:"touch"`                 // it is a phone, for example
	Far         []float64       `json:"far,omitempty"`         // width and height of its screen, while it is controlled
	MayScreen   bool            `json:"mayScreen"`             // it may see this screen at any time
	Heard       bool            `json:"heard"`                 // its sound plays here
	Hears       bool            `json:"hears"`                 // the other way round
	MayMedia    bool            `json:"mayMedia"`              // it may control what plays here
	Players     []Player        `json:"players"`               // what plays there
	Speakers    []sound.Speaker `json:"speakers"`
	MayTexts    bool            `json:"mayTexts"`        // it may read the text messages on this phone
	Texts       bool            `json:"texts"`           // this device may read those of that phone
	MayCall     bool            `json:"mayCall"`         // it may see and make calls with this phone
	Phone       *Call           `json:"phone,omitempty"` // the calls of that phone, if this device may see them
	Controls    bool            `json:"controls"`        // this device, now
	Controlled  bool            `json:"controlled"`      // by this device, now
}

// State is what the main window shows.
type State struct {
	Name         string               `json:"name"`
	ID           string               `json:"id"`
	Fingerprint  string               `json:"fingerprint"`
	Folder       string               `json:"folder"`
	Removed      bool                 `json:"removed"` // by another device of the group
	UseTor       bool                 `json:"useTor"`
	Tor          TorState             `json:"tor"`
	Devices      []Device             `json:"devices"`
	Me           Me                   `json:"me"`
	People       []Friend             `json:"people"`
	Asked        []Asked              `json:"asked"`   // people who want to connect
	Writers      []Writer             `json:"writers"` // people known from signed mail, who are no contacts yet
	Groups       []GroupInfo          `json:"groups"`  // carried here, or subscribed
	Pair         PairState            `json:"pair"`
	Held         int                  `json:"held"` // messages that wait for an answer
	Services     []Service            `json:"services"`
	Ports        map[string]Port      `json:"ports"` // of all services for programs
	HasCamera    bool                 `json:"hasCamera"`
	Filming      string               `json:"filming,omitempty"` // the device that has the camera of this one
	Tunnels      []Tunnel             `json:"tunnels"`
	Allowed      []Allowed            `json:"allowed"`
	Transfers    []Transfer           `json:"transfers"`
	Features     map[string]bool      `json:"features"`  // whether each is on
	CanShare     bool                 `json:"canShare"`  // the mouse and keyboard
	Apps         map[string]NotingApp `json:"apps"`      // whose notifications are shown elsewhere, or not
	HasMirror    bool                 `json:"hasMirror"` // this phone can show its notifications elsewhere
	HasCommands  bool                 `json:"hasCommands"`
	Commands     []Command            `json:"commands"`
	HasSound     bool                 `json:"hasSound"`
	HasSpeaker   bool                 `json:"hasSpeaker"`
	HasScreen    bool                 `json:"hasScreen"` // others can see this one
	CanWatch     bool                 `json:"canWatch"`
	DesktopAsks  bool                 `json:"desktopAsks"`
	ScreenAsks   []ScreenUser         `json:"screenAsks"`         // who wants to see it
	ScreenOffers []ScreenUser         `json:"screenOffers"`       // whose screen can be seen now
	Direct       DirectChoice         `json:"direct"`             // paths for screens
	Watchers     []ScreenUser         `json:"watchers"`           // who sees it
	Watching     *ScreenUser          `json:"watching,omitempty"` // whose screen is seen here
	HasMedia     bool                 `json:"hasMedia"`
	Answers      bool                 `json:"answers"` // to invitations are sent by mail
	CanQuiet     bool                 `json:"canQuiet"`
	Quiet        bool                 `json:"quiet"`       // this device is silent while its sound plays elsewhere
	KeepPlaying  bool                 `json:"keepPlaying"` // during the calls of a phone
	HasTexts     bool                 `json:"hasTexts"`
	HasCalls     bool                 `json:"hasCalls"` // this is a phone
	// ShareProblem tells why that does not work now.
	ShareProblem string     `json:"shareProblem"`
	Protection   Protection `json:"protection"`
	Skip         Skipped    `json:"skip"`
	Space        Space      `json:"space"`
	GroupSpace   GroupSpace `json:"groupSpace"`
	Phone        string     `json:"phone"` // why Android's calendar and contacts are not in sync
}

// State describes the running program.
func (a *App) State() (State, error) {
	peers, err := a.Profile.Peers()
	s := State{
		Name: a.Profile.Name(), ID: a.Profile.ID.Onion(), Fingerprint: a.Profile.ID.Fingerprint(),
		Folder: a.files.Folder(), Removed: a.group.Removed(), UseTor: a.on("tor"), Held: a.held(), Devices: []Device{},
		Protection: a.protection(), Skip: a.skipped(), Me: a.myself(), People: a.friends(), Groups: a.groupList(), Asked: a.asked(), Writers: a.writers(), GroupSpace: GroupSpace{(a.news.Size() + 999_999) / 1e6, a.postSpace.Load()},
	}
	links := a.node.Links()
	for _, p := range peers {
		d := Device{ID: p.ID.Onion(), Name: p.Name, Fingerprint: p.ID.Fingerprint(), Via: []string{}}
		for _, l := range links {
			if l.Peer == p.ID {
				d.Via = append(d.Via, l.Via)
			}
		}
		slices.Sort(d.Via)
		s.Devices = append(s.Devices, d)
	}
	slices.SortFunc(s.Devices, func(a, b Device) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	a.mu.Lock()
	defer a.mu.Unlock()
	s.HasSound, s.HasSpeaker = a.o.Record != nil, a.o.Play != nil
	a.screenState(&s)
	s.HasMedia, s.HasCommands, s.Commands = a.o.Media != nil || a.o.SetSpeaker != nil, a.o.Run != nil, a.rules.Commands
	s.Answers = a.rules.Answers
	s.CanQuiet, s.Quiet = a.o.RecordQuiet != nil, a.rules.Quiet
	s.KeepPlaying, s.Apps = a.rules.KeepPlaying, a.rules.Apps
	s.HasCalls, s.HasMirror, s.HasTexts = a.o.Calls != nil, a.o.Mirror != nil, a.o.Texts != nil
	s.CanShare, s.ShareProblem = a.o.Capture != nil, a.shareProblem
	for i := range s.Devices {
		s.Devices[i].Muted = slices.Contains(a.rules.Muted, s.Devices[i].ID)
		id := s.Devices[i].ID
		s.Devices[i].MayControl = slices.Contains(a.rules.Control, id)
		for _, c := range a.controlled {
			s.Devices[i].Controls = s.Devices[i].Controls || c.by == id && c.active
		}
		s.Devices[i].MayRun, s.Devices[i].Commands = slices.Contains(a.rules.Run, id), a.commands[id]
		s.Devices[i].MaySound, s.Devices[i].Hears = slices.Contains(a.rules.Sound, id), a.hearers[id] != nil
		s.Devices[i].Heard = a.heard != nil && a.heard.from.Onion() == id
		s.Devices[i].HasSound, s.Devices[i].HasSpeaker = a.statuses[id].Sound, a.statuses[id].Speaker
		s.Devices[i].MayMedia, s.Devices[i].Players = slices.Contains(a.rules.Media, id), moved(a.media[id], time.Since(a.mediaAt[id]))
		s.Devices[i].Speakers = a.speakersOf[id]
		s.Devices[i].MayMirror = slices.Contains(a.rules.Mirror, id)
		s.Devices[i].Battery = a.statuses[id].Battery
		s.Devices[i].CanRing = a.statuses[id].Ring
		if l, ok := a.mirrored[id]; ok {
			s.Devices[i].Mirrors = true
			s.Devices[i].Notes = slices.SortedFunc(maps.Values(l), func(x, y AppNote) int { return cmp.Or(cmp.Compare(y.Time, x.Time), cmp.Compare(x.Key, y.Key)) })
		}
		s.Devices[i].MayCall = slices.Contains(a.rules.Calls, id)
		s.Devices[i].MayTexts, s.Devices[i].Texts = slices.Contains(a.rules.Texts, id), a.statuses[id].Texts
		if p := a.phones[id]; p != nil {
			c := p.call
			s.Devices[i].Phone = &c
		}
		s.Devices[i].Side, s.Devices[i].HasHands, s.Devices[i].Touch = a.rules.Beside[id], a.statuses[id].Hands, a.statuses[id].Touch
		if c := a.controls[id]; c != nil && c.isReady() {
			s.Devices[i].Controlled = true
			c.mu.Lock()
			if c.w > 0 && c.h > 0 {
				s.Devices[i].Far = []float64{c.w, c.h}
			}
			c.mu.Unlock()
		}
		s.Devices[i].Clipboard = slices.Contains(a.rules.Clipboard, s.Devices[i].ID)
		s.Devices[i].ClipThere, s.Devices[i].AsksClip = a.autoClips[s.Devices[i].ID], a.asksClip(s.Devices[i].ID)
	}
	s.Transfers = []Transfer{}
	for _, m := range a.moving {
		s.Transfers = append(s.Transfers, m.t)
	}
	s.Tunnels, s.Allowed = a.tunnels()
	s.Tor, s.Pair, s.Services = a.tor, a.pair.PairState, slices.Clone(a.services)
	s.Phone, s.Space = a.problem, a.space
	s.Ports = a.allPorts()
	a.cameraState(&s)
	s.Features = map[string]bool{}
	for _, name := range Features {
		s.Features[name] = a.parts[name] != nil
	}
	return s, err
}

// Request is a call from the user interface. Only the fields that belong to Do
// are used.
type Request struct {
	Do      string     `json:"do"`
	Code    string     `json:"code"`
	Yes     bool       `json:"yes"`
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Account string     `json:"account"`
	Folder  string     `json:"folder"`
	Title   string     `json:"title"`
	Text    string     `json:"text"`
	Picture []byte     `json:"picture"` // a PNG file, for the clipboard
	Version OldVersion `json:"version"`
	Listen  string     `json:"listen"`
	Target  string     `json:"target"`
	Side    string     `json:"side"`

	// For calls.
	Action string `json:"action"`
	Number string `json:"number"`
	Phase  string `json:"phase"`
	Before int64  `json:"before"` // for "texts", in ms

	// For media players: Key is one of them.
	Players []Player `json:"players"`
	Value   int      `json:"value"`

	// For the notifications of apps on a phone.
	Key   string    `json:"key"`
	Notes []AppNote `json:"notes"`

	// For "screens": left, top, width and height of each, in the units of the pointer.
	Screens [][4]float64 `json:"screens"`

	Files []string `json:"files"` // for "file.send", with whole paths
	List  []string `json:"list"`  // of devices, or of fields of a contact

	Posting string `json:"posting"` // who may post in a group

	// For "collections" and "collection.add": "calendars" or "contacts".
	Kind  string `json:"kind"`
	Color string `json:"color"`

	// For "skip": all that is left out from now on.
	Folders []string `json:"folders"`
	Larger  int64    `json:"larger"`

	Port Port `json:"port"` // for "port", with zeros for the usual ones

	// For "account.add". Servers may leave out the port. Kind is "pop3", or IMAP is used.
	User      string       `json:"user"`
	Password  string       `json:"password"`
	Direct    DirectChoice `json:"direct"`
	Fetch     string       `json:"fetch"`
	Send      string       `json:"send"`
	Addresses []string     `json:"addresses"`
	Days      int          `json:"days"` // fetch only what is not older
	Tor       bool         `json:"tor"`
	Only      bool         `json:"only"` // the password stays on this device
}

// Call does what the user interface asks for. It can take a while, so it must
// not be called from where the user would notice.
func (a *App) Call(r Request) (any, error) {
	switch r.Do {
	case "state":
		return a.State()
	case "show":
		if a.o.Show == nil {
			return nil, errors.New("it runs without a window, as \"personalsync run\"")
		}
		a.o.Show(clean(r.Number, 40, false))
		return nil, nil
	case "rename":
		err := a.Profile.SetName(r.Name)
		a.changed()
		return nil, err
	case "pair.show":
		return nil, a.ShowCode(r.Kind == "friend")
	case "pair.read":
		return nil, a.ReadCode(r.Code, r.Kind == "friend")
	case "pair.answer":
		return nil, a.AnswerPairing(r.Yes)
	case "pair.cancel":
		a.CancelPairing()
		return nil, nil
	case "device.remove":
		id, err := identity.ParseOnion(r.ID)
		if err != nil {
			return nil, err
		}
		return nil, a.group.Remove(id)
	case "feature":
		return nil, a.SetFeature(r.Name, r.Yes)
	case "camera":
		return nil, a.cameraDo(r)
	case "port":
		return nil, a.SetPort(r.Name, r.Port)
	case "folders":
		return a.files.Folders(), nil
	case "skip":
		return nil, a.SetSkip(r.Folders, r.Larger)
	case "deleted":
		return a.Deleted(), nil
	case "restore":
		return nil, a.Restore(r.Name)
	case "versions":
		return a.Versions(), nil
	case "version.restore":
		return nil, a.RestoreVersion(r.Version)
	case "phone.answers":
		return nil, a.change(func(l *rules) error { l.Answers = r.Yes; return nil })
	case "phone.sources":
		return a.phoneSources()
	case "phone.take": // Kind and Name are those of the source
		n, err := a.takeContacts(phone.Source{Type: r.Kind, Name: r.Name})
		return map[string]int{"count": n}, err
	case "collections":
		return dav.Collections(a.files, r.Kind)
	case "collection.add":
		id, err := dav.Create(a.files, r.Kind, r.Name, r.Color)
		return map[string]string{"id": id}, err
	case "collection.change":
		return nil, dav.Change(a.files, r.ID, r.Name, r.Color)
	case "collection.remove":
		return nil, dav.Delete(a.files, r.ID)
	case "skip.want":
		return nil, a.Want(r.Name, r.Yes)
	case "elsewhere":
		return a.Elsewhere(r.Folder)
	case "protect":
		return nil, a.Protect(r.Yes)
	case "encrypt":
		return nil, a.SetEncrypted(r.Yes)
	case "code.new":
		code, err := a.NewCode()
		return map[string]string{"code": code}, err
	case "notify":
		return a.SendNote(r.ID, r.Title, r.Text)
	case "mute":
		return nil, a.mute(r.ID, r.Yes)
	case "file.send":
		return nil, a.sendPaths(r.ID, r.Files)
	case "clipboard.share":
		return nil, a.shareClip(r.ID, r.Yes)
	case "clipboard.send":
		if r.Action == "current" {
			return nil, a.SendCurrent(r.ID, r.Text, r.Picture)
		}
		if len(r.Picture) > 0 {
			return nil, a.SendPicture(r.ID, r.Picture)
		}
		return nil, a.SendClip(r.ID, r.Text)
	case "clipboard.changed":
		a.ClipChanged(r.Text)
		return nil, nil
	case "control.allow":
		return nil, a.allowControl(r.ID, r.Yes)
	case "control.stop": // what others do here
		a.stopControl(r.ID)
		return nil, nil
	case "control.start":
		return nil, a.Control(r.ID)
	case "share": // the mouse and keyboard
		return nil, a.setBeside(r.ID, r.Side)
	case "screens":
		var l []remote.Screen
		for _, s := range r.Screens {
			if s[2] >= 1 && s[3] >= 1 {
				l = append(l, remote.Screen{X: s[0], Y: s[1], W: s[2], H: s[3]})
			}
		}
		a.mu.Lock()
		a.screens = l
		a.mu.Unlock()
		return nil, nil
	case "find":
		return nil, a.Find(r.ID, !r.Yes)
	case "commands.allow":
		return nil, a.allowCommands(r.ID, r.Yes)
	case "command.set":
		return nil, a.setCommand(r.Name, r.Text)
	case "command.run":
		return nil, a.runThere(r.ID, r.Name)
	case "sound.quiet":
		return nil, a.change(func(l *rules) error { l.Quiet = r.Yes; return nil })
	case "sound.allow":
		return nil, a.allowSound(r.ID, r.Yes)
	case "sound":
		return nil, a.soundDo(r)
	case "screen.allow":
		return nil, a.allowScreen(r.ID, r.Yes)
	case "screen.answer":
		return nil, a.answerScreen(r.ID, r.Kind, r.Yes)
	case "screen.stop": // seeing this one
		a.stopWatchers(r.ID)
		return nil, nil
	case "screen.direct":
		return nil, a.setDirect(r.Direct)
	case "screen.offer":
		return nil, a.offerScreen(r.ID)
	case "screen.decline":
		if d, err := identity.ParseOnion(r.ID); err == nil {
			a.screenOffered(ScreenUser{ID: d.Onion()}, false)
		}
		return nil, nil
	case "screen.watch":
		return nil, a.Watch(r.ID)
	case "screen.sound": // of the one that is seen
		return nil, a.hearScreen(r.ID, r.Yes)
	case "screen.end":
		a.stopWatching(r.ID)
		return nil, nil
	case "media.allow":
		return nil, a.allowMedia(r.ID, r.Yes)
	case "media.now": // from Android
		a.mediaNow(r.Players)
		return nil, nil
	case "picture": // of a player or a notification
		b, err := a.thumbOf(r.ID, r.Key, time.Minute)
		if err != nil {
			return nil, err
		}
		return map[string]string{"picture": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)}, nil
	case "media.do":
		return nil, a.mediaDo(r.ID, r.Key, r.Action, r.Value)
	case "mirror.allow":
		return nil, a.allowMirror(r.ID, r.Yes)
	case "mirror.hide": // Name is the app's
		return nil, a.hideApp(r.Name, r.Yes)
	case "mirror.now": // from Android
		a.mirrorNow(r.Notes)
		return nil, nil
	case "mirror.dismiss":
		return nil, a.mirrorDo(r.ID, r.Key, "dismiss", "")
	case "mirror.reply":
		return nil, a.mirrorDo(r.ID, r.Key, "reply", r.Text)
	case "mirror.press": // Text is the button
		return nil, a.mirrorDo(r.ID, r.Key, "press", r.Text)
	case "people":
		return a.findPeople(r.Text), nil
	case "text":
		return nil, a.sendText(r.ID, r.Number, r.Text)
	case "calls.keepplaying":
		return nil, a.keepPlaying(r.Yes)
	case "texts.allow":
		return nil, a.allowTexts(r.ID, r.Yes)
	case "texts": // of another phone
		return a.readTexts(r.ID, r.Key, r.Before)
	case "texts.picture":
		b, err := a.textPicture(r.ID, r.Key)
		if err != nil {
			return nil, err
		}
		return map[string]string{"picture": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)}, nil
	case "calls.allow":
		return nil, a.allowCalls(r.ID, r.Yes)
	case "call.do": // on another phone
		return nil, a.callDo(r.ID, r.Action, r.Number)
	case "call.now": // from Android
		return nil, a.callNow(r.Phase, r.Number, r.Name)
	case "control.end":
		a.EndControl(r.ID)
		return nil, nil
	case "tunnel.add":
		return nil, a.addTunnel(r.Listen, r.ID, r.Target)
	case "tunnel.remove":
		return nil, a.removeTunnel(r.Listen)
	case "tunnel.allow":
		return nil, a.allow(r.Target, r.ID)
	case "tunnel.deny":
		return nil, a.deny(r.Target, r.ID)
	case "programs":
		pass, err := a.Profile.AppPassword()
		return map[string]string{
			"password": pass, "mailUser": moxserver.User, "davUser": dav.User, "ldapUser": ldap.User, "ldapBase": ldap.Base, "newsUser": nntp.User, "chatUser": chat.User, "xmppUser": chat.User + "@" + xmpp.Domain,
		}, err
	case "outbox":
		return a.outbox(), nil
	case "outbox.send":
		return nil, a.outside(func(d disk.FS) error {
			accounts, err := account.Load(d)
			if err != nil && len(accounts) == 0 {
				return err
			}
			return SendHeld(d, accounts, r.ID, r.Account, r.Yes)
		})
	case "outbox.take":
		return nil, a.outside(func(d disk.FS) error {
			accounts, err := account.Load(d)
			if err != nil && len(accounts) == 0 {
				return err
			}
			return TakeHeld(d, accounts, r.ID, a.Profile.ID)
		})
	case "sent":
		return a.sentMail(), nil
	case "outbox.drop":
		return nil, a.outside(func(d disk.FS) error { return DropHeld(d, r.ID) })
	case "mail":
		return a.mail(cmp.Or(r.Folder, "Inbox"), 50), nil
	case "accounts":
		return a.accounts(), nil
	case "account.add":
		return nil, a.addAccount(r)
	case "account.check":
		return a.checkAccount(r.Name)
	case "account.remove":
		return nil, errors.Join(a.outside(func(d disk.FS) error { return account.Remove(d, r.Name) }), a.Profile.SetMailPassword(r.Name, ""))
	case "account.back":
		return nil, a.outside(func(d disk.FS) error { return SendBack(d, r.Name, r.Yes) })
	case "account.only":
		return nil, a.outside(func(d disk.FS) error { return OnlyHere(a.Profile, d, r.Name, r.Yes) })
	case "account.via":
		return nil, a.sendVia(r.Name, r.ID)
	}
	if f := personRequests[r.Do]; f != nil {
		return f(a, r)
	}
	if f := groupRequests[r.Do]; f != nil {
		return f(a, r)
	}
	return nil, fmt.Errorf("unknown request %q", r.Do)
}

// outside changes files in the same way as the command line does, and then
// makes sure that the change is noticed.
func (a *App) outside(f func(disk.FS) error) error {
	if err := f(a.folder); err != nil {
		return err
	}
	return a.files.Scan(a.ctx)
}

// Held is a message in the outbox.
type Held struct {
	ID      string    `json:"id"`
	From    string    `json:"from"`
	To      []string  `json:"to"`
	Subject string    `json:"subject"`
	Created time.Time `json:"created"`
	Ask     string    `json:"ask,omitempty"`  // why it is held, if it is
	Likely  []string  `json:"likely"`         // accounts to suggest
	Text    string    `json:"text"`           // what will happen otherwise
	Take    string    `json:"take,omitempty"` // the device that should send it but is away
}

func (a *App) outbox() []Held {
	accounts := account.All(a.files, func(string, error) {})
	out, linked := []Held{}, a.linkedNow()
	for _, e := range send.List(a.files) {
		if e.Answer.Drop {
			continue
		}
		p := e.Plan(accounts, a.mailRule)
		if h := p.Account.Holder; p.Ask == "" && h != (identity.ID{}) && a.group.Gone(h) && len(p.Provider) > 0 {
			p.Ask = "only a device that was removed had the password. Remove the account and add it again"
		}
		h := Held{ID: e.ID, From: e.From, To: e.Status.To, Subject: e.Subject, Created: e.Created, Ask: p.Ask, Likely: append([]string{}, p.Likely...)}
		if p.Ask == "" {
			h.Text = "Will be sent with " + p.Account.Name
			if len(p.Waits) > 0 {
				h.Text = "Goes directly to a device of " + strings.Join(p.Waits, ", ")
				if p.Until.IsZero() {
					h.Text += " once one is online"
				} else {
					h.Text += ", or from " + p.Until.Local().Format("15:04") + " on through the provider"
				}
				if len(p.Provider) > 0 {
					h.Text += ". For the others, with " + p.Account.Name
				}
			}
			if p.Device != (identity.ID{}) && len(p.Provider) > 0 {
				h.Text += " by " + DeviceName(a.Profile, p.Device)
				if p.Device != a.Profile.ID && !linked[p.Device] && p.Account.Holder == (identity.ID{}) {
					h.Take = DeviceName(a.Profile, p.Device)
				}
			}
			if e.Status.Reason != "" {
				h.Text += ". Last try: " + e.Status.Reason
			}
		}
		out = append(out, h)
	}
	return out
}

// SendHeld answers which account to send a message with. With always it is used
// for that address from now on.
func SendHeld(d disk.FS, accounts []account.Account, id, name string, always bool) error {
	e, err := entry(d, id)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(accounts, func(a account.Account) bool { return a.Name == name })
	if i < 0 {
		return fmt.Errorf("no usable account %q", name)
	}
	a := accounts[i]
	if a.Send.Server == "" {
		return fmt.Errorf("account %s is only for fetching", a.Name)
	}
	if got, ok, _ := account.Choose(accounts, e.From); always && (!ok || got.Name != a.Name) {
		a.Addresses = append(slices.Clone(a.Addresses), e.From)
		if err := account.Save(d, a, a.Password); err != nil {
			return err
		}
	}
	return send.Choose(d, e, a)
}

// TakeHeld lets this device send a message in place of another.
func TakeHeld(d disk.FS, accounts []account.Account, id string, self identity.ID) error {
	e, err := entry(d, id)
	if err != nil {
		return err
	}
	p := e.Plan(accounts, nil)
	switch {
	case p.Ask != "":
		return errors.New(p.Ask + ". Choose an account to send it with")
	case p.Device == (identity.ID{}):
		return errors.New("it is not decided yet which device sends it")
	case p.Device == self:
		return errors.New("this device already sends it")
	case e.Answer.Drop:
		return errors.New("it is not to be sent")
	case p.Account.Holder != (identity.ID{}):
		return errors.New("only the other device has the password")
	}
	return send.Take(d, e, p.Account, self)
}

// DropHeld answers not to send a message.
func DropHeld(d disk.FS, id string) error {
	e, err := entry(d, id)
	if err != nil {
		return err
	}
	return send.Drop(d, e)
}

func entry(d disk.FS, id string) (send.Entry, error) {
	list, err := send.Load(d)
	if err != nil {
		return send.Entry{}, err
	}
	i := slices.IndexFunc(list, func(e send.Entry) bool { return e.ID == id })
	if i < 0 {
		return send.Entry{}, fmt.Errorf("no message %q in the outbox", id)
	}
	return list[i], nil
}

// Message is one in a list of mail.
type Message struct {
	ID        string    `json:"id"`
	From      string    `json:"from"`
	Subject   string    `json:"subject"`
	Time      time.Time `json:"time"`
	Unread    bool      `json:"unread"`
	Signature string    `json:"signature"` // "known", "unknown", "other", "changed" or "none"
	By        string    `json:"by,omitempty"`
	Direct    bool      `json:"direct"` // it came without a provider
}

func (a *App) mail(folder string, most int) []Message {
	out := []Message{}
	list := mail.List(a.files, folder)
	for _, it := range list[:min(len(list), most)] {
		b, err := mail.Content(a.files, it.Message)
		if err != nil {
			continue
		}
		m := Message{ID: it.Key, Time: it.Received, Unread: !slices.Contains(it.Flags, `\seen`), Signature: "none"}
		if h, err := netmail.ReadMessage(bytes.NewReader(b)); err == nil {
			m.From, m.Subject = decode(h.Header.Get("From")), decode(h.Header.Get("Subject"))
		}
		by, _, err := sign.Check(b)
		switch {
		case errors.Is(err, sign.ErrNone):
		case err != nil:
			m.Signature = "changed"
		case by == a.Profile.ID || a.Profile.Trusted(by):
			m.Signature, m.By = "known", DeviceName(a.Profile, by)
		default:
			m.Signature, m.By = a.whoSigned(b, by)
			m.Direct = it.Key == directKey(b)
		}
		out = append(out, m)
	}
	return out
}

func decode(s string) string {
	if d, err := new(mime.WordDecoder).DecodeHeader(s); err == nil {
		s = d
	}
	return strings.Join(strings.Fields(s), " ")
}

// Account is a mail account as shown to the user, without its password.
type Account struct {
	Name       string   `json:"name"`
	User       string   `json:"user"`
	Fetch      string   `json:"fetch,omitempty"`
	Send       string   `json:"send,omitempty"`
	Addresses  []string `json:"addresses"`
	Via        string   `json:"via,omitempty"` // onion address of the device that always sends
	IMAP       bool     `json:"imap,omitempty"`
	Back       bool     `json:"back,omitempty"`   // changes are sent back to the provider
	Holder     string   `json:"holder,omitempty"` // onion address of the only device with the password
	HolderName string   `json:"holderName,omitempty"`
	Problem    string   `json:"problem,omitempty"`
}

func (a *App) accounts() []Account {
	out := []Account{}
	for _, x := range account.All(a.files, func(name string, err error) {
		out = append(out, Account{Name: name, Problem: err.Error(), Addresses: []string{}})
	}) {
		v := Account{Name: x.Name, User: x.User, Fetch: x.Server, IMAP: x.Protocol == "imap", Back: x.Back != 0, Send: x.Send.Server, Addresses: append([]string{}, x.Addresses...)}
		if x.Send.Device != (identity.ID{}) {
			v.Via = x.Send.Device.Onion()
		}
		if x.Holder != (identity.ID{}) {
			v.Holder, v.HolderName = x.Holder.Onion(), DeviceName(a.Profile, x.Holder)
		}
		out = append(out, v)
	}
	return out
}

// addAccount logs in first, so that mistakes show at once.
func (a *App) addAccount(r Request) error {
	x := account.Account{Name: r.Name, User: strings.TrimSpace(r.User), Password: r.Password, Days: r.Days, Tor: r.Tor}
	// Without encryption only works to this device itself, for testing.
	security := func(s string) string {
		if strings.HasPrefix(s, "127.0.0.1:") {
			return "none"
		}
		return ""
	}
	if r.Fetch != "" {
		x.Protocol, x.Folders = "imap", []account.Folder{{Remote: "INBOX", Local: "Inbox"}}
		x.Server, x.Security = account.Endpoint(r.Fetch, security(r.Fetch), "993", "143")
		if r.Kind == "pop3" {
			x.Protocol, x.Folders = r.Kind, nil
			x.Server, x.Security = account.Endpoint(r.Fetch, security(r.Fetch), "995", "110")
		}
	}
	if r.Send != "" {
		x.Send.Server, x.Send.Security = account.Endpoint(r.Send, security(r.Send), "465", "587")
		for _, s := range r.Addresses {
			if s = strings.TrimSpace(s); s != "" {
				x.Addresses = append(x.Addresses, s)
			}
		}
		if len(x.Addresses) == 0 && strings.Contains(x.User, "@") {
			x.Addresses = []string{x.User}
		}
	}
	for _, old := range account.All(a.files, func(string, error) {}) {
		if old.Name == x.Name {
			return fmt.Errorf("there already is an account %q", x.Name)
		}
	}
	if err := x.Check(); err != nil {
		return err
	}
	limit := time.Minute
	if x.Tor {
		limit = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(a.ctx, limit)
	defer cancel()
	if c := a.tryAccount(ctx, x); c.Fetching != "" {
		return errors.New("fetching: " + c.Fetching)
	} else if c.Sending != "" {
		return errors.New("sending: " + c.Sending)
	}
	return a.outside(func(d disk.FS) error { return SaveAccount(a.Profile, d, x, x.Password, r.Only) })
}

// AccountCheck is what came of logging in with an account. Without a problem,
// Fetching and Sending are empty.
type AccountCheck struct {
	Folders  []string `json:"folders"`
	Fetching string   `json:"fetching"`
	Sending  string   `json:"sending"`
}

var errNoAnswer = errors.New("the server did not answer in time")

func (a *App) tryAccount(ctx context.Context, x account.Account) (c AccountCheck) {
	say := func(err error) string {
		if ctx.Err() == context.DeadlineExceeded {
			err = errNoAnswer // and not that the connection was closed
		}
		return err.Error()
	}
	if x.Protocol != "" {
		folders, err := fetch.Check(ctx, x, a.dialTor)
		if c.Folders = folders; err != nil {
			c.Fetching = say(err)
		}
	}
	if x.Send.Server != "" {
		if err := send.Check(ctx, x, a.dialTor); err != nil {
			c.Sending = say(err)
		}
	}
	return c
}

func (a *App) checkAccount(name string) (AccountCheck, error) {
	for _, x := range account.All(a.files, func(string, error) {}) {
		if x.Name == name {
			x, err := x.Unlock(a.Profile.ID, a.Profile.MailPassword)
			if err != nil {
				return AccountCheck{}, err
			}
			ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
			defer cancel()
			return a.tryAccount(ctx, x), nil
		}
	}
	return AccountCheck{}, fmt.Errorf("no usable account %q", name)
}

func (a *App) sendVia(name, device string) error {
	var id identity.ID
	if device != "" {
		var err error
		if id, err = identity.ParseOnion(device); err != nil {
			return err
		}
	}
	return a.outside(func(d disk.FS) error {
		list, err := account.Load(d)
		i := slices.IndexFunc(list, func(x account.Account) bool { return x.Name == name })
		if i < 0 {
			return errors.Join(fmt.Errorf("no usable account %q", name), err)
		}
		if list[i].Holder != (identity.ID{}) {
			return fmt.Errorf("only %s has the password, so it sends", DeviceName(a.Profile, list[i].Holder))
		}
		list[i].Send.Device = id
		return account.Save(d, list[i], list[i].Password)
	})
}

// CallJSON is Call for user interfaces in another language.
func (a *App) CallJSON(request []byte) []byte {
	var out struct {
		Call   json.RawMessage `json:"call,omitempty"` // whatever was sent, to tell answers apart
		Result any             `json:"result"`
		Error  string          `json:"error,omitempty"`
	}
	var r struct {
		Call json.RawMessage `json:"call"`
		Request
	}
	err := json.Unmarshal(request, &r)
	if err == nil {
		out.Call = r.Call
		out.Result, err = a.Call(r.Request)
	}
	if err != nil {
		out.Error = err.Error()
	}
	b, err := json.Marshal(out)
	if err != nil {
		return []byte(`{"error":"cannot encode the answer"}`)
	}
	return b
}
