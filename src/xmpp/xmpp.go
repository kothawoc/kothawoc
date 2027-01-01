package xmpp

import (
	"cmp"
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"kothawoc/chat"
	"kothawoc/post"
)

const (
	infoNS    = "http://jabber.org/protocol/disco#info"
	itemsNS   = "http://jabber.org/protocol/disco#items"
	mucNS     = "http://jabber.org/protocol/muc"
	mamNS     = "urn:xmpp:mam:2"
	rsmNS     = "http://jabber.org/protocol/rsm"
	uploadNS  = "urn:xmpp:http:upload:0"
	carbonNS  = "urn:xmpp:carbons:2"
	retractNS = "urn:xmpp:message-retract:1"
	replyNS   = "urn:xmpp:reply:0"
	markerNS  = "urn:xmpp:chat-markers:0"
	idNS      = "urn:xmpp:sid:0"
	marksNS   = "urn:xmpp:bookmarks:1"
	pubsubNS  = "http://jabber.org/protocol/pubsub"

	mostPage    = 100
	mostHistory = 50 // messages when a program enters a room
)

func jidOf(r *chat.Room) string {
	if r.Direct {
		return r.ID + "@" + Domain
	}
	return r.ID + "@" + groups
}

func split(jid string) (local, domain, resource string) {
	jid, resource, _ = strings.Cut(jid, "/")
	local, domain, ok := strings.Cut(jid, "@")
	if !ok {
		return "", jid, resource
	}
	return local, domain, resource
}

// room finds the room that somebody writes to.
func (s *Server) room(jid string) (chat.Log, bool) {
	local, domain, _ := split(jid)
	l, ok := s.Stream.Log(local)
	return l, ok && jidOf(&l.Room) == local+"@"+domain
}

func (x *session) stanza(n *node) error {
	switch n.XMLName.Local {
	case "iq":
		if t := n.attr("type"); t != "get" && t != "set" {
			return nil // an answer to nothing
		}
		body, problem := x.query(n)
		to := ""
		if t := n.attr("to"); t != "" {
			to = " from='" + esc(t) + "'"
		}
		if problem != "" {
			kind := "cancel"
			if problem == "forbidden" {
				kind = "auth"
			}
			return x.write(fmt.Sprintf("<iq type='error' id='%s'%s to='%s'><error type='%s'><%s xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error></iq>", esc(n.attr("id")), to, esc(x.full()), kind, problem))
		}
		return x.write(fmt.Sprintf("<iq type='result' id='%s'%s to='%s'>%s</iq>", esc(n.attr("id")), to, esc(x.full()), body))
	case "presence":
		return x.presence(n)
	case "message":
		return x.message(n)
	}
	return nil
}

// Questions

func info(identity string, features ...string) string {
	var b strings.Builder
	b.WriteString("<query xmlns='" + infoNS + "'>" + identity)
	for _, f := range append(features, infoNS, itemsNS) {
		b.WriteString("<feature var='" + f + "'/>")
	}
	return b.String() + "</query>"
}

// query answers an iq, or says which problem there is.
func (x *session) query(n *node) (answer, problem string) {
	if len(n.Nodes) == 0 {
		return "", "bad-request"
	}
	q, set := &n.Nodes[0], n.attr("type") == "set"
	local, domain, nick := split(n.attr("to"))
	server := domain == "" || domain == Domain && (local == "" || local == chat.User)
	switch ns := q.XMLName.Space; {
	case ns == "urn:ietf:params:xml:ns:xmpp-bind" && set:
		if x.resource != "" {
			return "", "not-allowed"
		}
		x.resource = q.text("resource")
		if x.resource == "" || len(x.resource) > 200 {
			x.resource = rand.Text()[:10]
		}
		return "<bind xmlns='" + ns + "'><jid>" + esc(x.full()) + "</jid></bind>", ""
	case x.resource == "":
		return "", "not-allowed"
	case ns == "urn:xmpp:ping" && domain == groups && nick != "" && !x.in(local):
		return "", "not-acceptable" // this is how programs ask whether they are still in a room
	case ns == "urn:ietf:params:xml:ns:xmpp-session", ns == "urn:xmpp:ping":
		return "", ""
	case ns == infoNS && !set:
		return x.about(n.attr("to"), q)
	case ns == itemsNS && !set:
		return x.items(domain, local, q), ""
	case ns == "jabber:iq:roster" && server:
		if set {
			return "", "not-allowed" // people are added in Kothawoc
		}
		return x.roster(), ""
	case ns == carbonNS && set && server:
		x.mu.Lock()
		x.carbons = q.XMLName.Local == "enable"
		x.mu.Unlock()
		return "", ""
	case ns == "vcard-temp" && !set:
		name := ""
		if l, ok := x.s.room(n.attr("to")); ok {
			name = l.Name
		} else if me, ok := x.s.Stream.House.Me(); ok && server {
			name = me.Name
		}
		if name == "" {
			return "", "item-not-found"
		}
		return "<vCard xmlns='vcard-temp'><FN>" + esc(name) + "</FN></vCard>", ""
	case ns == "jabber:iq:private" && !set && server:
		if q.child("storage:bookmarks", "storage") == nil {
			return "", "item-not-found"
		}
		return "<query xmlns='" + ns + "'>" + x.storage() + "</query>", ""
	case ns == pubsubNS && !set && server:
		return x.pubsub(q)
	case ns == mamNS && q.XMLName.Local == "query":
		if !set {
			return "<query xmlns='" + mamNS + "'><x xmlns='jabber:x:data' type='form'><field type='hidden' var='FORM_TYPE'><value>" + mamNS + "</value></field><field type='jid-single' var='with'/><field type='text-single' var='start'/><field type='text-single' var='end'/></x></query>", ""
		}
		return x.history(n.attr("to"), q)
	case ns == uploadNS && domain == uploads && !set:
		name, size := q.attr("filename"), q.attr("size")
		bytes, err := strconv.ParseInt(size, 10, 64)
		if err != nil || bytes <= 0 || bytes > mostFile {
			return "", "not-acceptable"
		}
		u := x.s.newSlot(post.FileName(name), q.attr("content-type"))
		if u == "" {
			return "", "resource-constraint"
		}
		return fmt.Sprintf("<slot xmlns='%s'><put url='%s'/><get url='%s'/></slot>", uploadNS, esc(u), esc(u)), ""
	}
	return "", "service-unavailable"
}

func (x *session) in(room string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	_, in := x.rooms[room]
	return in
}

func (x *session) about(to string, q *node) (answer, problem string) {
	local, domain, _ := split(to)
	if q.attr("node") != "" && domain != Domain {
		return "", "item-not-found"
	}
	switch {
	case local == "" && domain == groups:
		return info("<identity category='conference' type='text' name='Kothawoc'/>", mucNS), ""
	case local == "" && domain == uploads:
		return strings.Replace(info("<identity category='store' type='file' name='Kothawoc'/>", uploadNS), "</query>",
			fmt.Sprintf("<x xmlns='jabber:x:data' type='result'><field var='FORM_TYPE' type='hidden'><value>%s</value></field><field var='max-file-size'><value>%d</value></field></x></query>", uploadNS, mostFile), 1), ""
	case local == "" || local == chat.User && domain == Domain:
		return info("<identity category='server' type='im' name='Kothawoc'/><identity category='account' type='registered'/><identity category='pubsub' type='pep'/>",
			mamNS, carbonNS, "urn:xmpp:ping", "vcard-temp", idNS, marksNS+"#compat", pubsubNS+"#publish-options"), ""
	}
	l, ok := x.s.room(to)
	if !ok {
		return "", "item-not-found"
	}
	if l.Direct {
		return info("<identity category='client' type='pc'/>", replyNS, retractNS, markerNS, "jabber:x:oob"), ""
	}
	return info("<identity category='conference' type='text' name='"+esc(l.Name)+"'/>", mucNS, "muc_persistent", "muc_membersonly", "muc_nonanonymous", "muc_hidden", "muc_unmoderated", mamNS, idNS, replyNS, retractNS), ""
}

func (x *session) items(domain, local string, q *node) string {
	var b strings.Builder
	b.WriteString("<query xmlns='" + itemsNS + "'>")
	switch {
	case domain == groups && local == "":
		for _, r := range x.all() {
			if !r.Direct {
				fmt.Fprintf(&b, "<item jid='%s' name='%s'/>", esc(jidOf(&r)), esc(r.Name))
			}
		}
	case local == "" && domain != uploads && q.attr("node") == "":
		b.WriteString("<item jid='" + groups + "' name='Groups'/><item jid='" + uploads + "' name='Files'/>")
	}
	return b.String() + "</query>"
}

func (x *session) all() (out []chat.Room) {
	x.s.Stream.Look(func(logs []*chat.Log, _ int) {
		for _, l := range logs {
			if l.Here() {
				out = append(out, l.Room)
			}
		}
	})
	return out
}

func rosterItem(r *chat.Room) string {
	return fmt.Sprintf("<item jid='%s' name='%s' subscription='both'/>", esc(jidOf(r)), esc(r.Name))
}

func (x *session) roster() string {
	var b strings.Builder
	b.WriteString("<query xmlns='jabber:iq:roster'>")
	for _, r := range x.all() {
		if r.Direct {
			b.WriteString(rosterItem(&r))
		}
	}
	return b.String() + "</query>"
}

// storage has the groups as bookmarks, so that programs enter them by themselves.
func (x *session) storage() string {
	var b strings.Builder
	me, _ := x.s.Stream.House.Me()
	b.WriteString("<storage xmlns='storage:bookmarks'>")
	for _, r := range x.all() {
		if !r.Direct {
			fmt.Fprintf(&b, "<conference jid='%s' name='%s' autojoin='true'><nick>%s</nick></conference>", esc(jidOf(&r)), esc(r.Name), esc(me.Name))
		}
	}
	return b.String() + "</storage>"
}

func (x *session) pubsub(q *node) (answer, problem string) {
	items := q.child("", "items")
	if items == nil {
		return "", "feature-not-implemented"
	}
	var b strings.Builder
	switch node := items.attr("node"); node {
	case "storage:bookmarks":
		b.WriteString("<item id='current'>" + x.storage() + "</item>")
	case marksNS:
		me, _ := x.s.Stream.House.Me()
		for _, r := range x.all() {
			if !r.Direct {
				fmt.Fprintf(&b, "<item id='%s'><conference xmlns='%s' name='%s' autojoin='true'><nick>%s</nick></conference></item>", esc(jidOf(&r)), marksNS, esc(r.Name), esc(me.Name))
			}
		}
	default:
		return "", "item-not-found"
	}
	return fmt.Sprintf("<pubsub xmlns='%s'><items node='%s'>%s</items></pubsub>", pubsubNS, esc(items.attr("node")), b.String()), ""
}

// Presence

func (x *session) presence(n *node) error {
	to, kind := n.attr("to"), n.attr("type")
	local, domain, _ := split(to)
	if to == "" {
		if kind != "" {
			x.mu.Lock()
			x.ready = false
			x.mu.Unlock()
			return nil
		}
		x.mu.Lock()
		was := x.ready
		x.ready = true
		x.mu.Unlock()
		if was {
			return nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "<presence from='%s' to='%s'/>", esc(x.full()), esc(x.full()))
		for _, r := range x.all() {
			if r.Direct {
				b.WriteString(x.friendPresence(&r))
				x.differs(r.ID, rosterItem(&r)+x.friendPresence(&r))
			}
		}
		if err := x.write(b.String()); err != nil {
			return err
		}
		return x.news()
	}
	if domain != groups {
		return nil
	}
	l, ok := x.s.room(to)
	if !ok {
		return x.write(fmt.Sprintf("<presence type='error' from='%s' to='%s' id='%s'><x xmlns='%s'/><error type='cancel'><item-not-found xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error></presence>", esc(to), esc(x.full()), esc(n.attr("id")), mucNS))
	}
	x.mu.Lock()
	_, in := x.rooms[local]
	x.mu.Unlock()
	if kind == "unavailable" {
		x.mu.Lock()
		delete(x.rooms, local)
		x.mu.Unlock()
		return x.write(x.occupant(&l, x.nick(&l, x.myself()), x.myself(), "unavailable", n.attr("id"), "110"))
	}
	if in && n.child(mucNS, "x") == nil {
		return nil // only another state
	}
	return x.enter(l.ID, n)
}

func (x *session) friendPresence(r *chat.Room) string {
	kind := ""
	if !r.Online {
		kind = " type='unavailable'"
	}
	return fmt.Sprintf("<presence from='%s/kothawoc' to='%s'%s/>", esc(jidOf(r)), esc(x.full()), kind)
}

func (x *session) myself() chat.Person { p, _ := x.s.Stream.House.Me(); return p }

// nick is a name that only one has in the room.
func (x *session) nick(l *chat.Log, p chat.Person) string {
	same := func(q chat.Person) bool { return q.ID != p.ID && q.Name == p.Name }
	if slices.ContainsFunc(l.People, same) || p.ID != x.myself().ID && same(x.myself()) {
		return p.Name + " " + p.ID[:min(6, len(p.ID))]
	}
	return p.Name
}

func (x *session) occupant(l *chat.Log, nick string, p chat.Person, kind, id string, codes ...string) string {
	affiliation, role, jid := "member", "participant", "p-"+p.ID+"@"+Domain
	if p.ID == x.myself().ID {
		jid = x.full()
		if l.Owner {
			affiliation, role = "owner", "moderator"
		} else if !l.MayWrite {
			role = "visitor"
		}
	}
	if kind == "unavailable" {
		role = "none"
	}
	if kind != "" {
		kind = " type='" + kind + "'"
	}
	if id != "" {
		id = " id='" + esc(id) + "'"
	}
	b := fmt.Sprintf("<presence from='%s/%s' to='%s'%s%s><x xmlns='%s#user'><item affiliation='%s' role='%s' jid='%s'/>", esc(jidOf(&l.Room)), esc(nick), esc(x.full()), kind, id, mucNS, affiliation, role, esc(jid))
	for _, c := range codes {
		b += "<status code='" + c + "'/>"
	}
	return b + "</x></presence>"
}

// occupant is somebody in a room, as a program was told.
type occupant struct {
	chat.Person
	nick, xml string
}

// occupants are all in a room. The user is not among its People.
func (x *session) occupants(l *chat.Log) map[string]occupant {
	out, me := map[string]occupant{}, x.myself()
	for _, p := range l.People {
		nick := x.nick(l, p)
		out[p.ID] = occupant{p, nick, x.occupant(l, nick, p, "", "")}
	}
	nick := x.nick(l, me)
	out[me.ID] = occupant{me, nick, x.occupant(l, nick, me, "", "", "110")}
	return out
}

// moved says who left, who came, and who has another name or other rights. x.mu is held.
func (x *session) moved(l *chat.Log) string {
	var gone, come strings.Builder
	was, now, me := x.there[l.ID], x.occupants(l), x.myself()
	for id, o := range was {
		n, still := now[id]
		if still && n.nick == o.nick {
			continue
		}
		var codes []string
		if still {
			codes = append(codes, "303")
		}
		if id == me.ID {
			codes = append(codes, "110")
		}
		s := x.occupant(l, o.nick, o.Person, "unavailable", "", codes...)
		if still {
			s = strings.Replace(s, "'/><status", "' nick='"+esc(n.nick)+"'/><status", 1)
		}
		gone.WriteString(s)
	}
	for id, o := range now {
		if o.xml != was[id].xml {
			come.WriteString(o.xml)
		}
	}
	x.there[l.ID] = now
	return gone.String() + come.String()
}

func (x *session) subject(l *chat.Log) string {
	return fmt.Sprintf("<message type='groupchat' from='%s' to='%s'><subject>%s</subject></message>", esc(jidOf(&l.Room)), esc(x.full()), esc(cmp.Or(l.About, l.Name)))
}

// enter shows a program a room: who is there, what was said, and what it is about.
func (x *session) enter(room string, n *node) error {
	x.mu.Lock() // so that nothing is told twice, or not at all
	defer x.mu.Unlock()
	log, ok := x.s.Stream.Log(room)
	if !ok {
		return nil
	}
	l := &log
	var b strings.Builder
	me := x.myself()
	x.there[l.ID] = x.occupants(l)
	for id, o := range x.there[l.ID] {
		if id != me.ID {
			b.WriteString(o.xml)
		}
	}
	nick, codes := x.nick(l, me), []string{"110", "100"}
	if _, _, asked := split(n.attr("to")); asked != nick {
		codes = append(codes, "210")
	}
	b.WriteString(x.occupant(l, nick, me, "", n.attr("id"), codes...))
	most, since := mostHistory, time.Time{}
	if h := n.child(mucNS, "x").child("", "history"); h != nil {
		if v, err := strconv.Atoi(h.attr("maxstanzas")); err == nil && v >= 0 {
			most = min(v, 500)
		}
		if h.attr("maxchars") == "0" {
			most = 0
		}
		if v, err := strconv.Atoi(h.attr("seconds")); err == nil && v >= 0 {
			since = time.Now().Add(-time.Duration(v) * time.Second)
		}
		if t, err := time.Parse(time.RFC3339, h.attr("since")); err == nil {
			since = t
		}
	}
	list := l.Events[l.Latest(most):]
	for _, e := range list {
		if s, at := x.show(l, e, true); s != "" && at.After(since) {
			b.WriteString(s)
		}
	}
	x.told[l.ID] = x.subject(l)
	b.WriteString(x.told[l.ID])
	x.rooms[l.ID] = last(l)
	return x.writeNow(b.String())
}

func last(l *chat.Log) int {
	if n := len(l.Events); n > 0 {
		return l.Events[n-1].Pos
	}
	return 0
}

// Messages

// show is an event as a message, or "" if it says nothing to programs.
func (x *session) show(l *chat.Log, e chat.Event, old bool) (string, time.Time) {
	if e.What != chat.Text && e.What != chat.Gone && e.What < 0 {
		return "", time.Time{}
	}
	room, kind := jidOf(&l.Room), "chat"
	if !l.Direct {
		kind = "groupchat"
	}
	if e.What == chat.Gone {
		if old {
			return "", time.Time{}
		}
		from, to := x.between(l, e.By)
		return fmt.Sprintf("<message xmlns='jabber:client' type='%s' from='%s' to='%s' id='%s'><retract xmlns='%s' id='%s'/></message>", kind, esc(from), esc(to), chat.GoneName(e.Key, e.Of), retractNS, esc(x.s.idOf(l, chat.Name(e.Key, e.Of)))), time.Now()
	}
	m, ok := x.s.Stream.House.Message(l.ID, e.Key)
	if !ok || e.What >= len(m.Files) {
		return "", time.Time{}
	}
	// Times have no fractions of seconds, and some programs sort by them.
	m.Time = m.Time.Add(time.Duration(e.Pos%1000) * time.Millisecond)
	id := chat.Name(e.Key, e.What)
	from, to := x.between(l, m.Author)
	by := x.me()
	if !l.Direct {
		by = room
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<message xmlns='jabber:client' type='%s' from='%s' to='%s' id='%s'>", kind, esc(from), esc(to), esc(x.s.theirs(id)))
	if e.What >= 0 {
		u := esc(x.s.fileURL(m.Files[e.What].Ref, m.Files[e.What].Name, m.Files[e.What].Size))
		fmt.Fprintf(&b, "<body>%s</body><x xmlns='jabber:x:oob'><url>%s</url></x>", u, u)
	} else {
		b.WriteString("<body>" + esc(m.Plain) + "</body>")
	}
	if first, known := l.First(m.Answers); known && m.Answers != "" && e.What <= 0 {
		if of, ok := x.s.Stream.House.Message(l.ID, m.Answers); ok {
			to := room
			if !l.Direct {
				to += "/" + x.nick(l, of.Author)
			} else if of.Mine {
				to = x.me()
			}
			fmt.Fprintf(&b, "<reply xmlns='%s' to='%s' id='%s'/>", replyNS, esc(to), esc(x.s.idOf(l, chat.Name(m.Answers, first))))
		}
	}
	fmt.Fprintf(&b, "<stanza-id xmlns='%s' by='%s' id='%s'/><markable xmlns='%s'/>", idNS, esc(by), esc(id), markerNS)
	x.s.mu.Lock()
	origin := x.s.origin[id]
	x.s.mu.Unlock()
	if origin != "" { // by which Profanity knows its own message when that comes back
		fmt.Fprintf(&b, "<origin-id xmlns='%s' id='%s'/>", idNS, esc(origin))
	}
	if old {
		fmt.Fprintf(&b, "<delay xmlns='urn:xmpp:delay' from='%s' stamp='%s'/>", esc(by), stamp(m.Time))
	}
	return b.String() + "</message>", m.Time
}

// between are the addresses of a message: who wrote it, and who gets it.
func (x *session) between(l *chat.Log, by chat.Person) (from, to string) {
	room := jidOf(&l.Room)
	switch {
	case !l.Direct:
		return room + "/" + x.nick(l, by), x.full()
	case by.ID == x.myself().ID:
		return x.full(), room
	}
	return room + "/kothawoc", x.full()
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// theirs is the ID that the program gave a message itself, or ours.
func (s *Server) theirs(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cmp.Or(s.sent[id], id)
}

// idOf is the one to name a message with: in rooms that of the server, else the writer's.
func (s *Server) idOf(l *chat.Log, id string) string {
	if !l.Direct {
		return id
	}
	return s.theirs(id)
}

// ours finds our key for either.
func (s *Server) ours(id string) string {
	s.mu.Lock()
	for k, v := range s.sent {
		if v == id {
			id = k
			break
		}
	}
	s.mu.Unlock()
	key, _ := chat.ParseName(id)
	return key
}

// news are the messages that came while no program was here.
func (x *session) news() error {
	x.mu.Lock()
	pos := x.pos
	x.mu.Unlock()
	for _, r := range x.all() {
		if !r.Direct || r.Unread == 0 {
			continue
		}
		l, ok := x.s.Stream.Log(r.ID)
		if !ok {
			continue
		}
		from := 0
		for i, e := range l.Events {
			if e.Key == l.Read && l.Read != "" {
				from = i + 1
			}
		}
		for _, e := range l.Events[from:] {
			if !e.Message() {
				continue
			}
			k := l.ID + " " + chat.Name(e.Key, e.What)
			x.s.mu.Lock()
			had := x.s.given[k]
			if len(x.s.given) > 10000 {
				clear(x.s.given)
			}
			x.s.given[k] = true
			x.s.mu.Unlock()
			if had || e.Pos > pos {
				continue
			}
			if m, ok := x.s.Stream.House.Message(l.ID, e.Key); !ok || m.Mine {
				continue
			}
			if s, _ := x.show(&l, e, true); s != "" {
				if err := x.write(s); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// follow tells the program what happens.
func (x *session) follow() {
	for {
		var logs []chat.Log
		now := 0
		x.mu.Lock()
		pos := x.pos
		x.mu.Unlock()
		wake := x.s.Stream.Look(func(all []*chat.Log, n int) {
			now = n
			for _, l := range all {
				if last(l) > pos {
					logs = append(logs, l.Copy())
				}
			}
		})
		for i := range logs {
			l := &logs[i]
			from := slices.IndexFunc(l.Events, func(e chat.Event) bool { return e.Pos > pos })
			for _, e := range l.Events[from:] {
				if x.tell(l, e) != nil {
					x.conn.Close()
					return
				}
			}
		}
		x.mu.Lock()
		x.pos = now
		x.mu.Unlock()
		select {
		case <-wake:
		case <-x.done:
			return
		}
	}
}

func (x *session) differs(room, s string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	was := x.told[room]
	x.told[room] = s
	return was != s
}

func (x *session) tell(l *chat.Log, e chat.Event) error {
	x.s.saying.RLock()
	x.s.saying.RUnlock() //lint:ignore SA2001 it only waits
	x.mu.Lock()
	ready, carbons := x.ready, x.carbons
	seen, in := x.rooms[l.ID]
	x.mu.Unlock()
	if !ready {
		return nil
	}
	if e.What == chat.Joined || e.What == chat.Changed {
		if l.Direct {
			if !x.differs(l.ID, rosterItem(&l.Room)+x.friendPresence(&l.Room)) {
				return nil
			}
			return x.write(fmt.Sprintf("<iq type='set' id='%s' to='%s'><query xmlns='jabber:iq:roster'>%s</query></iq>", rand.Text(), esc(x.full()), rosterItem(&l.Room)) + x.friendPresence(&l.Room))
		}
		if in {
			x.mu.Lock()
			defer x.mu.Unlock()
			b := x.moved(l)
			if s := x.subject(l); s != x.told[l.ID] {
				x.told[l.ID] = s
				b += s
			}
			if b == "" {
				return nil
			}
			return x.writeNow(b)
		}
		return nil
	}
	if e.What == chat.Left {
		if l.Direct {
			return x.write(fmt.Sprintf("<iq type='set' id='%s' to='%s'><query xmlns='jabber:iq:roster'><item jid='%s' subscription='remove'/></query></iq>", rand.Text(), esc(x.full()), esc(jidOf(&l.Room))))
		}
		x.mu.Lock()
		delete(x.rooms, l.ID)
		x.mu.Unlock()
		if in {
			return x.write(x.occupant(l, x.nick(l, x.myself()), x.myself(), "unavailable", "", "110", "321"))
		}
		return nil
	}
	if !l.Direct {
		if !in || e.Pos <= seen {
			return nil
		}
	}
	s, _ := x.show(l, e, false)
	if s == "" {
		return nil
	}
	if l.Direct {
		mine := e.By.ID == x.myself().ID
		if e.What != chat.Gone {
			x.s.mu.Lock()
			x.s.given[l.ID+" "+chat.Name(e.Key, e.What)] = true
			x.s.mu.Unlock()
			m, ok := x.s.Stream.House.Message(l.ID, e.Key)
			mine = ok && m.Mine
		}
		if mine {
			if !carbons || x.wrote(e) {
				return nil
			}
			s = fmt.Sprintf("<message from='%s' to='%s' type='chat'><sent xmlns='%s'><forwarded xmlns='urn:xmpp:forward:0'>%s</forwarded></sent></message>", esc(x.me()), esc(x.full()), carbonNS, s)
		}
	}
	return x.write(s)
}

// wrote says whether this program sent or deleted the message, and so knows.
func (x *session) wrote(e chat.Event) bool {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	name := chat.Name(e.Key, e.What)
	if e.What == chat.Gone {
		name = chat.GoneName(e.Key, chat.Text)
	}
	return x.s.sent["by "+name] == x.resource
}

func (x *session) message(n *node) error {
	l, ok := x.s.room(n.attr("to"))
	refuse := func(problem, why string) error {
		return x.write(fmt.Sprintf("<message type='error' from='%s' to='%s' id='%s'><error type='cancel'><%s xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/><text xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'>%s</text></error></message>", esc(n.attr("to")), esc(x.full()), esc(n.attr("id")), problem, esc(why)))
	}
	if n.attr("type") == "error" {
		return nil
	}
	house := x.s.Stream.House
	body := ""
	if b := n.child("jabber:client", "body"); b != nil {
		body = strings.TrimRight(b.Text, " \t") // Thunderbird offers OTR encryption with blanks after the text
	}
	if !ok {
		if body == "" {
			return nil
		}
		return refuse("item-not-found", "there is nobody and no group with that address")
	}
	// To one person in a room, which would otherwise reach all. Some programs also send
	// that they saw something in this way.
	_, _, one := split(n.attr("to"))
	if !l.Direct && (one != "" || n.attr("type") != "groupchat") && n.child(markerNS, "displayed") == nil {
		if body == "" && n.child(retractNS, "retract") == nil {
			return nil
		}
		return refuse("not-acceptable", "only messages to the whole group are possible here; write to a friend directly")
	}
	if d := n.child(markerNS, "displayed"); d != nil {
		if key := x.s.ours(d.attr("id")); key != "" {
			if house.ReadUpTo(l.ID, key) == nil {
				x.s.Stream.Refresh()
			}
		}
		return nil
	}
	if r := n.child(retractNS, "retract"); r != nil {
		key := x.s.ours(r.attr("id"))
		x.s.mu.Lock()
		x.s.sent["by "+chat.GoneName(key, chat.Text)] = x.resource
		x.s.mu.Unlock()
		if err := house.Unsay(l.ID, key); err != nil {
			x.s.mu.Lock()
			delete(x.s.sent, "by "+chat.GoneName(key, chat.Text))
			x.s.mu.Unlock()
			return refuse("not-allowed", err.Error())
		}
		x.s.Stream.Refresh()
		return nil
	}
	if n.child("urn:xmpp:message-correct:0", "replace") != nil {
		return refuse("not-allowed", "messages cannot be changed afterwards; delete it and write another")
	}
	if n.child("", "encrypted") != nil {
		return refuse("not-acceptable", "turn off encryption in this program: what you write is encrypted on its way to others in any case")
	}
	if body == "" {
		return nil // such as that somebody types
	}
	answers := ""
	if r := n.child(replyNS, "reply"); r != nil {
		key := x.s.ours(r.attr("id"))
		if _, here := house.Message(l.ID, key); here { // otherwise the quote says what it is about
			answers = key
			body = withoutQuote(body, n.child("urn:xmpp:fallback:0", "fallback"))
		}
	}
	var files []post.File
	what := chat.Text
	if f, ok := x.s.uploaded(strings.TrimSpace(body)); ok {
		files, body, what = []post.File{f}, "", 0
	}
	x.s.saying.Lock()
	key, err := house.Say(l.ID, body, answers, files)
	if err != nil {
		x.s.saying.Unlock()
		return refuse("not-allowed", err.Error())
	}
	name := chat.Name(key, what)
	x.s.mu.Lock()
	if len(x.s.sent) > 10000 {
		clear(x.s.sent)
		clear(x.s.origin)
	}
	if id := n.attr("id"); id != "" {
		x.s.sent[name] = id
	}
	if o := n.child(idNS, "origin-id"); o != nil && o.attr("id") != "" {
		x.s.origin[name] = o.attr("id")
	}
	x.s.sent["by "+name] = x.resource
	x.s.mu.Unlock()
	x.s.saying.Unlock()
	if l.Unread > 0 { // who answers has read
		if len(l.Events) > 0 {
			for _, e := range slices.Backward(l.Events) {
				if e.Key != "" && e.What != chat.Gone {
					house.ReadUpTo(l.ID, e.Key)
					break
				}
			}
		}
	}
	x.s.Stream.Refresh()
	return nil
}

// withoutQuote leaves out what a program put there for others that show no answers.
func withoutQuote(body string, f *node) string {
	part := f.child("", "body")
	if part == nil || f.attr("for") != replyNS {
		return body
	}
	r := []rune(body)
	from, err1 := strconv.Atoi(part.attr("start"))
	to, err2 := strconv.Atoi(part.attr("end"))
	if err1 != nil || err2 != nil || from < 0 || to < from || to > len(r) {
		return body
	}
	return string(r[:from]) + string(r[to:])
}

// history answers from what is there (XEP-0313).
func (x *session) history(to string, q *node) (answer, problem string) {
	with, start, end := "", time.Time{}, time.Time{}
	if form := q.child("jabber:x:data", "x"); form != nil {
		for i := range form.Nodes {
			f := &form.Nodes[i]
			switch v := f.text("value"); f.attr("var") {
			case "with":
				with = v
			case "start":
				start, _ = time.Parse(time.RFC3339, v)
			case "end":
				end, _ = time.Parse(time.RFC3339, v)
			}
		}
	}
	type item struct {
		l  *chat.Log
		e  chat.Event
		id string
	}
	var logs []chat.Log
	_, domain, _ := split(to)
	if domain == groups {
		l, ok := x.s.room(to)
		if !ok {
			return "", "item-not-found"
		}
		logs = append(logs, l)
	} else {
		if with != "" {
			local, domain, _ := split(with)
			with = local + "@" + domain
		}
		x.s.Stream.Look(func(all []*chat.Log, _ int) {
			for _, l := range all {
				if l.Here() && l.Direct && (with == "" || with == jidOf(&l.Room)) {
					logs = append(logs, l.Copy())
				}
			}
		})
	}
	var list []item
	for i := range logs {
		for _, e := range logs[i].Events {
			if e.Message() {
				list = append(list, item{&logs[i], e, chat.Name(e.Key, e.What)})
			}
		}
	}
	slices.SortStableFunc(list, func(a, b item) int { return cmp.Compare(a.e.Pos, b.e.Pos) })
	most, back := mostPage, false
	set := q.child(rsmNS, "set")
	if v, err := strconv.Atoi(set.text0("max")); err == nil && v >= 0 {
		most = min(v, mostPage)
	}
	find := func(id string) int { return slices.IndexFunc(list, func(i item) bool { return i.id == id }) }
	if id := set.text0("after"); id != "" {
		i := find(id)
		if i < 0 {
			return "", "item-not-found"
		}
		list = list[i+1:]
	}
	if b := set.child("", "before"); b != nil {
		back = true
		if id := strings.TrimSpace(b.Text); id != "" {
			i := find(id)
			if i < 0 {
				return "", "item-not-found"
			}
			list = list[:i]
		}
	}
	type line struct{ id, xml string }
	var out []line
	complete := true
	n := len(list)
	for i := range n {
		it := list[i]
		if back {
			it = list[n-1-i]
		}
		s, at := x.show(it.l, it.e, false)
		if s == "" || !start.IsZero() && at.Before(start) || !end.IsZero() && at.After(end) {
			continue
		}
		if len(out) >= most {
			complete = false
			break
		}
		out = append(out, line{it.id, fmt.Sprintf("<message to='%s'%s><result xmlns='%s' queryid='%s' id='%s'><forwarded xmlns='urn:xmpp:forward:0'><delay xmlns='urn:xmpp:delay' stamp='%s'/>%s</forwarded></result></message>",
			esc(x.full()), fromAttr(to), mamNS, esc(q.attr("queryid")), esc(it.id), stamp(at), s)})
	}
	if back {
		slices.Reverse(out)
	}
	var b strings.Builder
	for _, o := range out {
		b.WriteString(o.xml)
	}
	if x.write(b.String()) != nil {
		return "", "internal-server-error"
	}
	b.Reset()
	fmt.Fprintf(&b, "<fin xmlns='%s'", mamNS)
	if complete {
		b.WriteString(" complete='true'")
	}
	fmt.Fprintf(&b, "><set xmlns='%s'>", rsmNS)
	if len(out) > 0 {
		fmt.Fprintf(&b, "<first>%s</first><last>%s</last>", esc(out[0].id), esc(out[len(out)-1].id))
	}
	return b.String() + "</set></fin>", ""
}

func fromAttr(to string) string {
	if to == "" {
		return ""
	}
	return " from='" + esc(to) + "'"
}

func (n *node) text0(name string) string {
	if n == nil {
		return ""
	}
	return n.text(name)
}
