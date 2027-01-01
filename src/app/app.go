// Package app is the whole program without a user interface. The graphical
// application, on Linux and Android, and the command line program both run it.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"kothawoc/disk"
	"kothawoc/filesync"
	"kothawoc/group"
	"kothawoc/identity"
	"kothawoc/lan"
	"kothawoc/link"
	"kothawoc/mail"
	"kothawoc/mail/account"
	"kothawoc/mail/send"
	"kothawoc/news"
	"kothawoc/people"
	"kothawoc/person"
	"kothawoc/phone"
	"kothawoc/pim"
	"kothawoc/profile"
	"kothawoc/relay"
	"kothawoc/remote"
	"kothawoc/screen"
	"kothawoc/sound"
	"kothawoc/store"
	"kothawoc/transport/tcp"
	"kothawoc/transport/tor"
	"kothawoc/tunnel"
)

// Where programs on this device connect, unless told otherwise.
const (
	DefaultDAV  = "127.0.0.1:5233"
	DefaultLDAP = "127.0.0.1:5389"
	DefaultNNTP = "127.0.0.1:1119"
	// As other Matrix servers have it. Programs in a browser only reach this address.
	DefaultMatrix = "127.0.0.1:8008"
	DefaultXMPP   = "127.0.0.1:5222"
	DefaultIMAP   = "127.0.0.1:5143"
	DefaultSMTP   = "127.0.0.1:5587"
	// The usual one of a relay. It is off at first, as few need it.
	DefaultSyncthing = "127.0.0.1:22067"
	TLSOffset        = 10000 // from the port without encryption
)

// Options say what to run.
type Options struct {
	Tor, LAN, TLS, Fetch bool
	// Addresses for programs on this device. Empty means none.
	DAV, LDAP, NNTP, Matrix, XMPP, IMAP, SMTP, Syncthing string
	// Must has the services, such as "imap", that must work. Others are left
	// out with a warning if their address is in use.
	// Those in it also go before what the user has switched on or off.
	Must map[string]bool
	// Listen accepts direct TCP connections, and Connect has addresses of
	// devices by name.
	Listen  string
	Connect map[string]string
	Log     *slog.Logger
	// Changed, if set, is called when State would be different. It must return
	// quickly, and may be called at any time until Stop returns.
	Changed func()
	// Reopened, if set, is called when the profile was opened again, before it is used.
	Reopened func(*profile.Profile)
	// Notify, if set, shows a notification. Without it, those of other devices
	// are refused.
	Notify func(Note) error
	// Inbox is the folder for files that other devices send. Without it, they are
	// refused. Received, if set, is told about each one, and may move it.
	Inbox    string
	Received func(path string) error
	// SetClipboard, if set, puts text on this device's clipboard.
	SetClipboard func(text string) error
	// WatchClipboard, if set, calls changed when something was copied, until ctx
	// ends, and GetClipboard reads it. That is only done if it is shared.
	WatchClipboard func(ctx context.Context, changed func())
	GetClipboard   func() (string, error)
	// The same for a picture, a PNG file. GetPicture gives nil if there is none, or
	// text. It is only asked when the user sends it.
	SetPicture func([]byte) error
	GetPicture func() ([]byte, error)
	// Remote, if set, lets other devices control this one, if the user allows it.
	Remote func(context.Context, remote.Tokens, func() []remote.Screen) (remote.Device, error)
	Touch  bool // it is made for fingers, such as a phone
	// Calls, if set, does something about calls: "answer", "reject", "mute", "end"
	// or "dial", which has a number.
	Calls func(action, number string) error
	// Text, if set, sends a text message with this phone.
	Text func(number, text string) error
	// Texts, if set, reads the messages of a thread until some time, or for "" the
	// latest of each, the latest first.
	Texts func(thread string, before int64, most int) ([]PhoneText, error)
	// TextPicture returns one of PhoneText.Pictures.
	TextPicture func(id string) ([]byte, error)
	// Battery, if set, tells how full it is, or nil.
	Battery func() *Battery
	// Ring, if set, makes a noise so that the device can be found, or stops it.
	Ring func(yes bool, by string) error
	// Mirror, if set, does something about a notification of an app on this phone:
	// "dismiss" or "reply".
	Mirror func(action, key, text string) error
	// Media, if set, controls a player here; see mediaMessage. WatchMedia tells what
	// there is and when it changes, unless something else does by "media.now".
	Media      func(player, action string, value int) error
	WatchMedia func(ctx context.Context, changed func([]Player))
	// The same for loudspeakers; see sound.SetSpeaker.
	SetSpeaker    func(speaker, action string, value int) error
	WatchSpeakers func(ctx context.Context, changed func([]sound.Speaker))
	// Record, if set, gives the sound of this device, and Play plays some.
	Record sound.Recorder
	Play   sound.Player
	// RecordQuiet, if set, does the same and keeps this device silent meanwhile.
	RecordQuiet sound.Recorder
	// RecordAsks says that the user has to begin that on this device each time.
	// RecordOver is called once nobody hears it any more.
	RecordAsks bool
	RecordOver func()
	// Camera, if set, switches on the one of this device, which is asked only when the
	// user wants that here, and TurnCamera changes to the one on the other side.
	Camera     func(context.Context) (screen.Source, error)
	TurnCamera func() error
	// ShowCamera, if set, makes a camera for programs here, with a name.
	ShowCamera func(name string) (CameraOut, error)
	// Screen, if set, opens the screen of this device, and Compress makes a stream of
	// it. Expand reads the stream of another one, for ShowScreen, which must return
	// quickly. ScreenOver is called once no device may see this one any more.
	Screen func(context.Context, remote.Tokens) (screen.Source, error)
	// DesktopAsks says that the desktop asks the user before Screen and Remote work,
	// but may remember the answer. It is then asked as soon as the user allows
	// something, as nobody may be there later.
	DesktopAsks bool
	ScreenOver  func()
	Compress    func() screen.Encoder
	Expand      func() (screen.Decoder, error)
	ShowScreen  func(screen.Picture)
	// DirectAlways looks for direct paths also without Tor, for tests.
	DirectAlways bool
	// Run, if set, runs a line in the shell.
	Run func(line string) error
	// Capture, if set, lets the mouse and keyboard here be used for other
	// computers.
	Capture func(context.Context) (remote.Capture, error)
	// Free tells how much space there is, instead of the system, for tests.
	Free func() (int64, error)
	// Show, if set, brings the window to the front.
	// number, if not empty, is one that the user may want to call.
	Show func(number string)
	// Phone, if set, is Android's calendar and contacts.
	Phone phone.System
	// Networks replaces the device's own list of its addresses. Android does not
	// let programs ask for it.
	Networks func() []netip.Prefix
}

// Defaults has everything on.
func Defaults() Options {
	return Options{Tor: true, LAN: true, Fetch: true, DAV: DefaultDAV, LDAP: DefaultLDAP, NNTP: DefaultNNTP, Matrix: DefaultMatrix, XMPP: DefaultXMPP, IMAP: DefaultIMAP, SMTP: DefaultSMTP}
}

// App is a running program.
type App struct {
	Profile *profile.Profile

	o      Options
	log    *slog.Logger
	ctx    context.Context
	stop   context.CancelFunc
	wg     tasks
	node   *link.Node
	relay  *relay.Server
	lan    *lan.Service
	files  *store.Store
	folder disk.FS
	group  *group.Group
	closer []func()

	listening net.Addr // for Options.Listen
	pass      string   // for programs on this device
	sender    *send.Sender
	switching sync.Mutex   // one feature at a time
	after     func() error // for Stop to do when all is closed
	failed    error        // what that returned

	mu       sync.Mutex
	err      error // why it stopped by itself
	services []Service
	tor      TorState
	torReady link.Transport // nil until it is
	pair     pairState
	kept     map[string]bool // devices that keepOne runs for, by transport
	// friendGone tells keepFriends that a link has ended.
	friendGone chan struct{}
	woken      chan struct{}    // see wakes
	chosen     map[string]bool  // features.json
	ports      map[string]Port  // ports.json
	parts      map[string]*part // features that are on
	rules      rules
	waiting    sync.Mutex             // for waitingFile
	open       map[string]*openTunnel // by Listen
	inPhone    *phone.Sync            // nil if that is off
	problem    string                 // of inPhone
	space      Space
	moving     []*moving // files on their way
	lastMove   int
	// Who controls this device now, by onion address, and what this one controls.
	controlled map[link.Channel]*controller
	controls   map[string]*controlling
	// For call.go: what this phone is doing, and what others are.
	// For status.go and mirror.go. The maps are by device.
	battery      *Battery // of this one
	statuses     map[string]status
	lowTold      map[string]bool     // whether the battery of a device was said to be low; longer than its links
	filming      *filming            // who has the camera of this device
	cameras      map[string]*filming // those of other devices, by device
	cameraEnded  map[string]bool     // by the user here
	appNotes     map[string]AppNote  // on this phone, by key
	mirrors      map[string]*mirrorTo
	players      []Player            // here
	playersAt    time.Time           // when that was so
	media        map[string][]Player // on others
	speakers     []sound.Speaker     // here
	speakersOf   map[string][]sound.Speaker
	thumbs       map[string][]byte         // small ones of players and appNotes, by name
	seen         map[string][]byte         // those of others, by device and name
	mediaAt      map[string]time.Time      // when that was so
	leftAt       map[identity.ID]time.Time // see learnLeft
	commands     map[string][]string       // of others
	hushed       []string                  // players paused for a call; nil if there is none
	talk         talks
	news         *news.Store
	passer       *news.Passer
	sentMu       sync.Mutex
	sentIDs      map[string]time.Time // Message-IDs that programs gave
	lendMu       sync.Mutex           // while fetching what others share
	postSpace    atomic.Int64         // MB
	mailMu       sync.Mutex
	mailQuota    map[person.ID]quota
	takeMu       sync.Mutex
	takenBack    map[string]taken // by person and file
	asksMu       sync.Mutex
	askCount     map[string]int // requests passed on, by device and day
	newsMu       sync.Mutex     // for the files about groups
	seenNews     uint64         // for notifications
	light        lightPosts
	looking      sync.Mutex        // at pictures
	found        map[string]*found // groups that others have, by name
	book         book              // for people.go
	persons      *people.Directory
	cardTime     map[person.ID]time.Time // when that of a friend came
	cardSent     [32]byte                // hash of the user's own
	heard        *heard                  // what plays here, for sound.go
	hearers      map[string]*hearer      // where the sound of this one plays
	watchers     map[string]*watcher     // who sees this screen
	screenAsks   map[string]*screenAsked // who wants to
	agreed       map[string]time.Time    // who may go on, and since when their link is lost
	direct       DirectChoice
	noDirect     map[string]time.Time  // when it did not work
	hands        map[string]bool       // of these, who may use the mouse and keyboard
	screenSound  map[string]bool       // and who may hear the sound
	screenOffers map[string]ScreenUser // whose screen can be seen now
	offerTime    map[string]time.Time
	watching     *watched                      // the screen that is seen here
	offered      map[string]time.Time          // to whom, and since when that waits for them
	doing        map[string]*again             // for soon
	mirrored     map[string]map[string]AppNote // on others
	call         Call
	callTime     int64
	rejected     bool // by another device
	phones       map[string]*phoneOf
	lastControl  map[string]time.Time // when that began or ended, by device
	screens      []remote.Screen
	// For newsreader.go: posts that were opened just now.
	openedPosts             []*news.Entry
	openedFirst, openedLast time.Time
	missed                  map[string][]missedCall // calls that other devices may not know of yet
	missedShown             map[string][]missedCall // those of other phones, not to show them twice
	// For share.go.
	shareWake    chan struct{}
	shareHold    chan chan struct{}
	shareProblem string
	shareAgain   bool              // the user wants another try
	clip         [32]byte          // hash of the last text on the clipboard
	clipNext     map[string]string // what goes to a device next
	autoClips    map[string]bool   // devices that have sharing it switched on
	askedClip    map[string]bool   // whether the user was asked about that since the start
	freshClip    map[string]bool   // devices to ask again
	look         chan struct{}     // for inPhone to look for changes
}

// Start runs a profile until Stop.
func Start(p *profile.Profile, o Options) (_ *App, err error) {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	a := &App{Profile: p, o: o, log: o.Log, kept: map[string]bool{}, chosen: map[string]bool{}, ports: map[string]Port{}, parts: map[string]*part{}, open: map[string]*openTunnel{}, controlled: map[link.Channel]*controller{}, lastControl: map[string]time.Time{}, phones: map[string]*phoneOf{}, missed: map[string][]missedCall{}, missedShown: map[string][]missedCall{}, statuses: map[string]status{}, lowTold: map[string]bool{}, cameras: map[string]*filming{}, cameraEnded: map[string]bool{}, mirrors: map[string]*mirrorTo{}, media: map[string][]Player{}, speakersOf: map[string][]sound.Speaker{}, mediaAt: map[string]time.Time{}, seen: map[string][]byte{}, leftAt: map[identity.ID]time.Time{}, commands: map[string][]string{}, offered: map[string]time.Time{}, autoClips: map[string]bool{}, askedClip: map[string]bool{}, freshClip: map[string]bool{}, clipNext: map[string]string{}, hearers: map[string]*hearer{}, watchers: map[string]*watcher{}, screenAsks: map[string]*screenAsked{}, agreed: map[string]time.Time{}, hands: map[string]bool{}, screenSound: map[string]bool{}, noDirect: map[string]time.Time{}, screenOffers: map[string]ScreenUser{}, offerTime: map[string]time.Time{}, doing: map[string]*again{}, mirrored: map[string]map[string]AppNote{}, shareWake: make(chan struct{}, 1), friendGone: make(chan struct{}, 1), woken: make(chan struct{}), shareHold: make(chan chan struct{}), controls: map[string]*controlling{}, look: make(chan struct{}, 1), cardTime: map[person.ID]time.Time{}, found: map[string]*found{}, askCount: map[string]int{}, sentIDs: map[string]time.Time{}, takenBack: map[string]taken{}, mailQuota: map[person.ID]quota{}, space: Space{Free: -1}}
	a.ctx, a.stop = context.WithCancel(context.Background())
	defer func() {
		if err != nil {
			a.Stop()
		}
	}()
	unlock, err := p.Lock()
	if err != nil {
		return nil, err
	}
	if p.Warning != nil {
		a.log.Warn("key store or encryption", "err", p.Warning)
	}
	a.closer = append(a.closer, func() { unlock() })
	if err := p.Load(rulesFile, &a.rules); err != nil {
		return nil, err
	}
	if err := errors.Join(p.Load(featuresFile, &a.chosen), p.Load(portsFile, &a.ports)); err != nil {
		return nil, err
	}
	signer, err := p.Signer()
	if err != nil {
		return nil, err
	}
	a.node = &link.Node{
		Signer: signer, Trusted: p.Trusted, Log: a.log,
		Services: map[string]link.Handler{pingService: servePing},
	}
	a.lan = &lan.Service{Node: a.node, Log: a.log, Networks: o.Networks}
	a.node.Services[leftService], a.node.Services[leftAllService] = a.sendLeft, a.sendLeftAll
	a.node.Services[deletedService], a.node.Services[restoreService] = a.sendDeleted, a.receiveRestore
	a.node.Services[versionService] = a.receiveVersions
	a.node.Services[notifyService] = a.receiveNote
	a.node.Services[controlService] = a.receiveControl
	a.node.Services[callService] = a.receiveCall
	a.node.Services[textsService] = a.receiveTexts
	a.node.Services[statusService], a.node.Services[findService] = told(a.receiveStatus), told(a.receiveFind)
	a.node.Services[mirrorService] = told(a.receiveMirror)
	a.node.Services[mediaService] = told(a.receiveMedia)
	a.node.Services[thumbService] = a.receiveThumb
	a.node.Services[autoClipService] = told(a.receiveAutoClip)
	a.node.Services[soundService] = a.receiveSound
	a.node.Services[screenService] = a.receiveScreen
	a.node.Services[directService] = a.receiveDirect
	a.node.Services[cameraService] = a.receiveCamera
	if err := a.loadDirect(); err != nil {
		a.log.Warn("direct paths", "err", err)
	}
	a.node.Services[commandService] = told(a.receiveCommand)
	a.node.Services[fileService], a.node.Services[clipService] = a.receiveFile, a.receiveClip
	a.node.Services[tunnel.Name] = tunnel.Handler(a.ctx, a.mayReach, a.log)
	a.relay = &relay.Server{Node: a.node, Log: a.log}
	a.node.Services[relay.Name] = a.relay.Handle
	a.node.Services[lan.Name] = func(l *link.Link, ch link.Channel, b []byte) {
		if a.on("lan") {
			a.lan.Handle(l, ch, b)
		}
	}
	st := p.Storage()
	lines, err := st.Lines()
	if err != nil {
		return nil, err
	}
	a.files, err = store.Open(p.Dir, p.ID, store.Options{
		Log: a.log, Disk: st.Disk, Lines: lines, Folder: st.Folder, Index: st.Index,
		Merge: store.Mergers{pim.Merger{}, mail.Merger{}}, Keep: mail.Keep, Trash: trash, Always: always, Free: a.free,
	})
	if err != nil {
		return nil, err
	}
	a.closer = append(a.closer, func() { a.files.Close() })
	if a.folder, err = st.Disk(a.files.Folder()); err != nil {
		return nil, err
	}
	a.closer = append(a.closer, func() { a.folder.Close() })
	a.persons = &people.Directory{Files: a.files}
	a.group = &group.Group{Files: a.files, Profile: p, Log: a.log, Changed: a.devicesChanged, People: a.persons}
	a.startPeople()
	a.talksChanged() // what is there already is no news
	if err := a.startNews(st); err != nil {
		return nil, err
	}
	syncer := &filesync.Service{Node: a.node, Store: a.files, Log: a.log}
	syncer.Register()
	a.log.Info("syncing", "folder", a.files.Folder())
	a.node.OnLink = func(l *link.Link) {
		a.changed()
		a.wg.Go(func() {
			select {
			case <-l.Done():
				a.gone(l.Peer)
				a.changed()
			case <-a.ctx.Done():
			}
		})
		syncer.OnLink(a.ctx, l)
		a.pullNews(l.Peer)
		a.passOn(nil)
		a.wg.Go(func() { a.sendWaiting(l.Peer) })
		a.wg.Go(func() { a.tellStatus(l.Peer) })
		a.learnLeft(l.Peer, false)
		if a.allowsRun(l.Peer.Onion()) {
			a.tellCommands(l.Peer.Onion())
		}
		if a.sharesClip(l.Peer.Onion()) {
			a.tellAutoClip(l.Peer.Onion(), false)
		}
		if a.allowsMedia(l.Peer.Onion()) {
			a.tellMedia(l.Peer.Onion())
		}
		if a.allowsMirror(l.Peer.Onion()) {
			a.mirror(l.Peer, true)
		}
		if a.allowsCalls(l.Peer.Onion()) {
			a.wg.Go(func() { a.tellCall(l.Peer) })
		}
		ping(l, a.log)
		a.keepLAN(l)
	}

	t := &tcp.Transport{ListenAddr: o.Listen}
	peers, err := p.Peers()
	if err != nil {
		return nil, err
	}
	for name, addr := range o.Connect {
		found := false
		for _, q := range peers {
			if q.Name == name {
				t.SetAddr(q.ID, addr)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("-connect: no trusted device is named %q", name)
		}
	}
	a.wg.Go(func() {
		if err := syncer.Run(a.ctx); err != nil && a.ctx.Err() == nil {
			a.log.Error("sync stopped", "err", err)
			a.mu.Lock()
			a.err = err
			a.mu.Unlock()
			a.stop()
		}
	})
	a.wg.Go(func() { a.group.Run(a.ctx) })
	a.wg.Go(a.watchFiles)
	a.wg.Go(a.watchSpace)
	a.wg.Go(a.watchClock)
	if o.WatchMedia != nil {
		a.wg.Go(func() { o.WatchMedia(a.ctx, a.mediaNow) })
	}
	if o.WatchSpeakers != nil {
		a.wg.Go(func() { o.WatchSpeakers(a.ctx, a.speakersNow) })
	}
	if o.Battery != nil {
		a.wg.Go(a.watchBattery)
	}
	if o.Capture != nil {
		a.wg.Go(a.share)
	}
	if o.WatchClipboard != nil {
		a.wg.Go(func() { o.WatchClipboard(a.ctx, a.readClip) })
	}
	a.serveControl()
	if err := a.startFeatures(); err != nil {
		return nil, err
	}
	a.startTunnels()
	if o.Listen != "" {
		ln, err := t.Listen(a.ctx)
		if err != nil {
			return nil, err
		}
		a.listening = ln.Addr()
		a.log.Info("listening", "addr", ln.Addr())
		a.wg.Go(func() { a.node.Serve(a.ctx, t.Name(), ln) })
	}
	if len(o.Connect) > 0 {
		a.wg.Go(func() { a.keepLinked(a.ctx, t, func(q profile.Peer) bool { return o.Connect[q.Name] != "" }) })
	}
	return a, nil
}

// Stop ends everything and waits for it.
func (a *App) Stop() error {
	a.stop()
	if a.node != nil {
		a.node.Close()
	}
	a.switching.Lock() // SetFeature starts nothing after this
	for _, name := range Features {
		a.stopPart(name)
	}
	a.switching.Unlock()
	a.wg.Wait()
	for i := len(a.closer) - 1; i >= 0; i-- {
		if i == 0 && a.after != nil { // the profile is still locked by us
			if a.failed = a.after(); a.failed != nil {
				a.log.Error("could not be changed", "err", a.failed)
			}
		}
		a.closer[i]()
	}
	a.closer = nil
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.err
}

// Done is closed when it ended, also if that was because of a problem.
func (a *App) Done() <-chan struct{} { return a.ctx.Done() }

func (a *App) changed() {
	select {
	case a.shareWake <- struct{}{}:
	default:
	}
	if a.o.Changed != nil && a.ctx.Err() == nil {
		a.o.Changed()
	}
}

// watchFiles tells about changes to what State shows from files.
func (a *App) watchFiles() {
	held, c := 0, a.files.Changed()
	for {
		now := a.held()
		if now > held && a.o.Notify != nil {
			a.o.Notify(Note{ID: "held", Title: "Mail is waiting for you", Text: "Choose the account to send it with."})
		}
		held = now
		select {
		case <-a.ctx.Done():
			return
		case <-c:
		}
		sleep(a.ctx, 200*time.Millisecond) // more often follows
		c = a.files.Changed()              // before looking, so that nothing is missed
		a.closeOld()
		a.tellFriends()
		a.talksChanged()
		a.mailWaiting()
		a.carryGroups()
		a.changed()
	}
}

// devicesChanged ends links to devices that are no longer trusted.
func (a *App) devicesChanged() {
	a.closeOld()
	a.forgetRemoved()
	a.changed()
}

func (a *App) setTor(s TorState) {
	a.mu.Lock()
	same := a.tor == s
	a.tor = s
	a.mu.Unlock()
	if !same {
		a.changed()
	}
}

func (a *App) runTor(ctx context.Context, tr *tor.Transport) error {
	var wg sync.WaitGroup
	defer wg.Wait() // tr is closed after this
	last := -1
	err := tr.Bootstrap(ctx, func(s tor.Status) {
		if s.Progress != last {
			last = s.Progress
			a.log.Info("tor starting", "percent", s.Progress, "status", s.Summary, "problem", s.Problem)
			a.setTor(TorState{Percent: int(s.Progress), Text: s.Summary, Problem: s.Problem})
		}
	})
	if err != nil {
		return err
	}
	ln, err := tr.Listen(ctx)
	if err != nil {
		return err
	}
	a.log.Info("tor ready", "address", a.Profile.ID.Onion())
	a.mu.Lock()
	a.torReady = tr
	a.mu.Unlock()
	a.setTor(TorState{Ready: true, Percent: 100})
	wg.Go(func() { a.keepLinked(ctx, tr, func(profile.Peer) bool { return true }) })
	wg.Go(func() { a.keepFriends(ctx, tr) })
	return a.node.Serve(ctx, tr.Name(), ln)
}

// keepLinked links to trusted devices, also ones added later.
func (a *App) keepLinked(ctx context.Context, t link.Transport, want func(profile.Peer) bool) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		changed := a.Profile.PeersChanged()
		peers, err := a.Profile.Peers()
		if err != nil {
			a.log.Error("cannot read trusted devices", "err", err)
		}
		for _, q := range peers {
			key := t.Name() + " " + q.ID.Onion()
			a.mu.Lock()
			start := want(q) && !a.kept[key]
			if start {
				a.kept[key] = true
			}
			a.mu.Unlock()
			if start {
				wg.Go(func() {
					a.keepOne(ctx, t, a.log.With("name", q.Name, "via", t.Name()), q.ID)
					a.mu.Lock()
					delete(a.kept, key)
					a.mu.Unlock()
				})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-time.After(30 * time.Second): // for changes by another program
		}
	}
}

// DeviceName is how a device is shown.
func DeviceName(p *profile.Profile, id identity.ID) string {
	switch id {
	case identity.ID{}:
		return "the device it was written on"
	case p.ID:
		return "this device"
	}
	peers, _ := p.Peers()
	for _, q := range peers {
		if q.ID == id && q.Name != "" {
			return q.Name
		}
	}
	return "unknown device " + id.Fingerprint()
}

// held counts the messages that wait for the user.
func (a *App) held() (n int) {
	accounts := account.All(a.files, func(string, error) {})
	for _, e := range send.List(a.files) {
		if !e.Answer.Drop && e.Plan(accounts, a.mailRule).Ask != "" {
			n++
		}
	}
	return n
}
