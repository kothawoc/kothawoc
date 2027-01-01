// Package matrix lets Matrix programs, such as Element, on this device read and write
// in conversations and groups. It is no Matrix server for others: it has one user, talks
// to no other server, and has what the programs need, in the way the client-server API
// (https://spec.matrix.org/v1.11/client-server-api/) describes it.
package matrix

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"personalsync/chat"
	"personalsync/post"
)

const (
	// Domain is part of all names. It never exists, and is never looked up.
	Domain = post.Domain

	mostBody   = 1 << 20
	mostUpload = 100 << 20
	mostWait   = time.Minute
	page       = 50
	first      = 20 // messages of each room at the start
	uploadLife = time.Hour
)

type object = map[string]any

// Server answers programs.
type Server struct {
	Stream *chat.Stream
	Log    *slog.Logger
	// Keep and Kept have what programs store, until the next start.
	Keep func(map[string]*Kept) error
	Kept map[string]*Kept

	pass string
	boot string // positions only mean something until the program ends
	done <-chan struct{}
	used func() // starts to look for messages when the first program comes

	saying  sync.RWMutex // held until the ID of what is said is known
	mu      sync.Mutex
	kept    map[string]*Kept  // by device
	keyed   map[string]bool   // devices that have to hear that keys changed
	poke    chan struct{}     // closed when that changes
	sent    map[string]string // event by device and transaction
	by      map[string]string // device and transaction by event
	uploads map[string]upload
}

type upload struct {
	post.File
	at   time.Time
	sent bool // it only stays as long as there is space
}

// Serve answers until done is closed.
func (s *Server) Serve(ln net.Listener, pass string, done <-chan struct{}) error {
	if s.kept = s.Kept; s.kept == nil {
		s.kept = map[string]*Kept{}
	}
	s.pass, s.boot, s.done = pass, rand.Text()[:8], done
	s.keyed, s.poke = map[string]bool{}, make(chan struct{})
	s.sent, s.by, s.uploads = map[string]string{}, map[string]string{}, map[string]upload{}
	var wg sync.WaitGroup
	s.used = sync.OnceFunc(func() {
		s.Stream.Refresh()
		wg.Go(func() { s.Stream.Run(done) })
	})
	defer wg.Wait()
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(s.Log.Handler(), slog.LevelDebug)}
	wg.Go(func() {
		<-done
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			srv.Close()
		}
	})
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// problem is an error as the API has it.
type problem struct {
	status     int
	code, text string
}

func (p problem) Error() string { return p.text }

func unknown(what string) error { return problem{404, "M_NOT_FOUND", what} }

func forbidden(why string) error { return problem{403, "M_FORBIDDEN", why} }

type request struct {
	*http.Request
	device string
}

func (r request) body(v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, mostBody)).Decode(v); err != nil && err != io.EOF {
		return problem{400, "M_BAD_JSON", "the request cannot be read"}
	}
	return nil
}

func answer(w http.ResponseWriter, v any, err error) {
	status := 200
	if err != nil {
		p := problem{400, "M_UNKNOWN", err.Error()}
		errors.As(err, &p)
		status, v = p.status, object{"errcode": p.code, "error": p.text}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	open := func(pattern string, f func(request) (any, error)) {
		method, path, _ := strings.Cut(pattern, " ")
		paths := []string{path}
		if strings.Contains(path, "/v3/") {
			paths = append(paths, strings.Replace(path, "/v3/", "/r0/", 1), strings.Replace(path, "/v3/", "/v1/", 1))
		}
		for _, p := range paths {
			mux.HandleFunc(method+" /_matrix"+p, func(w http.ResponseWriter, r *http.Request) {
				v, err := f(request{Request: r})
				answer(w, v, err)
			})
		}
	}
	handle := func(pattern string, f func(request) (any, error)) {
		open(pattern, func(r request) (any, error) {
			d, err := s.device(r.Request)
			if err != nil {
				return nil, err
			}
			r.device = d
			return f(r)
		})
	}
	fixed := func(pattern string, v any) {
		handle(pattern, func(request) (any, error) { return v, nil })
	}
	none := object{}

	open("GET /client/versions", func(request) (any, error) {
		return object{"versions": []string{"r0.6.1", "v1.1", "v1.2", "v1.3", "v1.4", "v1.5", "v1.6", "v1.7", "v1.8", "v1.9", "v1.10", "v1.11"}, "unstable_features": none}, nil
	})
	mux.HandleFunc("GET /.well-known/matrix/client", func(w http.ResponseWriter, r *http.Request) {
		answer(w, object{"m.homeserver": object{"base_url": "http://" + r.Host}}, nil)
	})
	open("GET /client/v3/login", func(request) (any, error) {
		return object{"flows": []object{{"type": "m.login.password"}}}, nil
	})
	open("POST /client/v3/login", s.login)
	open("POST /client/v3/register", func(request) (any, error) { return nil, forbidden("nobody can register here") })
	handle("POST /client/v3/logout", s.logout)
	handle("POST /client/v3/logout/all", s.logout)
	handle("GET /client/v3/account/whoami", func(r request) (any, error) { return object{"user_id": s.me(), "device_id": r.device}, nil })
	fixed("GET /client/v3/account/3pid", object{"threepids": []any{}})
	fixed("GET /client/v3/capabilities", object{"capabilities": object{
		"m.change_password": object{"enabled": false}, "m.set_displayname": object{"enabled": false}, "m.set_avatar_url": object{"enabled": false},
		"m.3pid_changes": object{"enabled": false}, "m.room_versions": object{"default": "10", "available": object{"10": "stable"}},
	}})
	handle("GET /client/v3/devices", func(r request) (any, error) { return object{"devices": []object{{"device_id": r.device}}}, nil })
	handle("GET /client/v3/devices/{id}", func(r request) (any, error) { return object{"device_id": r.PathValue("id")}, nil })
	fixed("PUT /client/v3/devices/{id}", none)
	fixed("GET /client/v3/pushrules/", object{"global": object{}})
	fixed("GET /client/v3/pushrules/global/", object{})
	fixed("GET /client/v3/pushers", object{"pushers": []any{}})
	fixed("GET /client/v3/notifications", object{"notifications": []any{}})
	fixed("GET /client/v3/voip/turnServer", none)
	fixed("GET /client/v3/thirdparty/protocols", none)
	fixed("GET /client/v3/publicRooms", object{"chunk": []any{}})
	fixed("POST /client/v3/publicRooms", object{"chunk": []any{}})
	handle("POST /client/v3/user_directory/search", s.search)
	fixed("POST /client/v3/user/{user}/filter", object{"filter_id": "1"})
	fixed("GET /client/v3/user/{user}/filter/{id}", none)
	handle("GET /client/v3/user/{user}/account_data/{kind}", s.load)
	handle("PUT /client/v3/user/{user}/account_data/{kind}", s.store)
	handle("GET /client/v3/user/{user}/rooms/{room}/account_data/{kind}", s.load)
	handle("PUT /client/v3/user/{user}/rooms/{room}/account_data/{kind}", s.store)
	fixed("GET /client/v3/user/{user}/rooms/{room}/tags", object{"tags": none})
	handle("GET /client/v3/profile/{user}", s.profile)
	handle("GET /client/v3/profile/{user}/displayname", s.profile)
	handle("GET /client/v3/profile/{user}/avatar_url", func(request) (any, error) { return none, nil })
	fixed("PUT /client/v3/presence/{user}/status", none)
	fixed("GET /client/v3/presence/{user}/status", object{"presence": "offline"})

	handle("GET /client/v3/sync", s.sync)
	handle("GET /client/v3/joined_rooms", s.joined)
	handle("GET /client/v3/rooms/{room}/messages", s.messages)
	handle("GET /client/v3/rooms/{room}/state", s.state)
	handle("GET /client/v3/rooms/{room}/state/{kind}", s.stateOf)
	handle("GET /client/v3/rooms/{room}/state/{kind}/{$}", s.stateOf)
	handle("GET /client/v3/rooms/{room}/state/{kind}/{key}", s.stateOf)
	handle("GET /client/v3/rooms/{room}/members", s.members)
	handle("GET /client/v3/rooms/{room}/joined_members", s.joinedMembers)
	handle("GET /client/v3/rooms/{room}/event/{event}", s.event)
	handle("GET /client/v3/rooms/{room}/context/{event}", s.context)
	handle("PUT /client/v3/rooms/{room}/send/{kind}/{txn}", s.send)
	handle("PUT /client/v3/rooms/{room}/redact/{event}/{txn}", s.redact)
	handle("POST /client/v3/rooms/{room}/receipt/{kind}/{event}", s.receipt)
	handle("POST /client/v3/rooms/{room}/read_markers", s.markers)
	fixed("PUT /client/v3/rooms/{room}/typing/{user}", none)
	handle("POST /client/v3/join/{room}", func(r request) (any, error) { _, err := s.room(r); return object{"room_id": r.PathValue("room")}, err })
	handle("POST /client/v3/rooms/{room}/join", func(r request) (any, error) { _, err := s.room(r); return object{"room_id": r.PathValue("room")}, err })
	handle("POST /client/v3/rooms/{room}/leave", func(request) (any, error) {
		return nil, forbidden("do that in PersonalSync: there you can leave a group, or disconnect from a friend")
	})
	handle("POST /client/v3/createRoom", s.create)
	for _, p := range []string{"", "/{rel}", "/{rel}/{kind}"} {
		fixed("GET /client/v3/rooms/{room}/relations/{event}"+p, object{"chunk": []any{}})
	}
	fixed("GET /client/v3/rooms/{room}/threads", object{"chunk": []any{}})

	// Nothing is encrypted here, as it stays on this device. Programs insist on keys
	// all the same; see kept.go.
	handle("POST /client/v3/keys/upload", s.uploadKeys)
	handle("POST /client/v3/keys/query", s.queryKeys)
	fixed("POST /client/v3/keys/claim", object{"one_time_keys": none, "failures": none})
	fixed("GET /client/v3/keys/changes", object{"changed": []any{}, "left": []any{}})
	handle("POST /client/v3/keys/device_signing/upload", s.uploadSigning)
	handle("POST /client/v3/keys/signatures/upload", s.uploadSignatures)
	handle("GET /client/v3/room_keys/version", s.backup)
	handle("GET /client/v3/room_keys/version/{version}", s.backup)
	handle("POST /client/v3/room_keys/version", s.setBackup)
	handle("PUT /client/v3/room_keys/version/{version}", s.setBackup)
	handle("DELETE /client/v3/room_keys/version/{version}", s.noBackup)
	fixed("GET /client/v3/room_keys/keys", object{"rooms": none})
	fixed("PUT /client/v3/room_keys/keys", object{"count": 0, "etag": "0"})
	fixed("PUT /client/v3/sendToDevice/{kind}/{txn}", none)

	for _, p := range []string{"/media/v3", "/client/v1/media"} {
		fixed("GET "+p+"/config", object{"m.upload.size": mostUpload})
		for _, x := range []string{"/download/{server}/{id}", "/download/{server}/{id}/{name}", "/thumbnail/{server}/{id}"} {
			mux.HandleFunc("GET /_matrix"+p+x, s.media)
		}
		mux.HandleFunc("GET /_matrix"+p+"/preview_url", func(w http.ResponseWriter, _ *http.Request) { answer(w, none, nil) }) // nobody is told who reads
	}
	handle("POST /media/v3/upload", s.upload)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.Log.Debug("a chat program asked for something unknown", "method", r.Method, "path", r.URL.Path)
		answer(w, nil, problem{404, "M_UNRECOGNIZED", "that is not known here"})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Programs that run in a browser need this. Nothing is given without the token.
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "X-Requested-With, Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// Logging in

func (s *Server) me() string {
	p, _ := s.Stream.House.Me()
	return userID(p.ID)
}

func userID(id string) string { return "@" + id + ":" + Domain }

func (s *Server) sign(device string) string {
	m := hmac.New(sha256.New, []byte(s.pass))
	m.Write([]byte("matrix token " + device))
	return hex.EncodeToString(m.Sum(nil))
}

// device finds out which program asks. The token stays good until the password changes.
func (s *Server) device(r *http.Request) (string, error) {
	t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		t = r.URL.Query().Get("access_token")
	}
	if t == "" {
		return "", problem{401, "M_MISSING_TOKEN", "log in first"}
	}
	sum, device, _ := strings.Cut(t, ".")
	if device == "" || subtle.ConstantTimeCompare([]byte(sum), []byte(s.sign(device))) != 1 {
		return "", problem{401, "M_UNKNOWN_TOKEN", "log in again"}
	}
	s.used()
	return device, nil
}

func (s *Server) login(r request) (any, error) {
	var q struct {
		Type, Password, User string
		Identifier           struct{ User string }
		Device               string `json:"device_id"`
	}
	if err := r.body(&q); err != nil {
		return nil, err
	}
	name := q.Identifier.User
	if name == "" {
		name = q.User
	}
	name, _, _ = strings.Cut(strings.TrimPrefix(name, "@"), ":")
	p, ok := s.Stream.House.Me()
	if !ok {
		return nil, forbidden("make your card in PersonalSync first, under People")
	}
	good := subtle.ConstantTimeCompare([]byte(q.Password), []byte(s.pass)) == 1
	if q.Type != "m.login.password" || !good || name != chat.User && name != p.ID {
		time.Sleep(time.Second)
		return nil, forbidden("the user is \"" + chat.User + "\", with the password that PersonalSync shows in its settings")
	}
	if q.Device == "" || len(q.Device) > 100 || strings.ContainsFunc(q.Device, func(r rune) bool { return r <= ' ' || r > '~' }) {
		q.Device = rand.Text()[:10]
	}
	return object{"user_id": userID(p.ID), "access_token": s.sign(q.Device) + "." + q.Device, "device_id": q.Device, "home_server": Domain}, nil
}

// People

func (s *Server) names() map[string]string {
	out := map[string]string{}
	s.Stream.Look(func(logs []*chat.Log, _ int) {
		for _, l := range logs {
			for _, p := range l.People {
				out[userID(p.ID)] = p.Name
			}
		}
	})
	if p, ok := s.Stream.House.Me(); ok {
		out[userID(p.ID)] = p.Name
	}
	return out
}

func (s *Server) profile(r request) (any, error) {
	name, ok := s.names()[r.PathValue("user")]
	if !ok {
		return nil, unknown("nobody has that name")
	}
	return object{"displayname": name}, nil
}

func (s *Server) search(r request) (any, error) {
	var q struct {
		Term string `json:"search_term"`
	}
	if err := r.body(&q); err != nil {
		return nil, err
	}
	list := []object{}
	for id, name := range s.names() {
		if strings.Contains(strings.ToLower(name), strings.ToLower(q.Term)) && id != s.me() {
			list = append(list, object{"user_id": id, "display_name": name})
		}
	}
	return object{"results": list, "limited": false}, nil
}

// direct says which rooms are conversations.
func (s *Server) direct() object {
	out := object{}
	s.Stream.Look(func(logs []*chat.Log, _ int) {
		for _, l := range logs {
			if l.Direct && l.Here() && len(l.People) > 0 {
				out[userID(l.People[0].ID)] = []string{roomID(l.ID)}
			}
		}
	})
	return out
}

// create finds the conversation that is there already. Others are made in the app.
func (s *Server) create(r request) (any, error) {
	var q struct{ Invite []string }
	if err := r.body(&q); err != nil {
		return nil, err
	}
	if len(q.Invite) == 1 {
		if l, ok := s.direct()[q.Invite[0]].([]string); ok {
			return object{"room_id": l[0]}, nil
		}
	}
	return nil, forbidden("make groups and connect with people in PersonalSync")
}

// Rooms

func roomID(id string) string { return "!" + id + ":" + Domain }

func (s *Server) room(r request) (chat.Log, error) {
	id, ok := strings.CutSuffix(strings.TrimPrefix(r.PathValue("room"), "!"), ":"+Domain)
	if ok {
		if l, ok := s.Stream.Log(id); ok {
			return l, nil
		}
	}
	return chat.Log{}, forbidden("there is no such room")
}

func (s *Server) joined(request) (any, error) {
	out := []string{}
	s.Stream.Look(func(logs []*chat.Log, _ int) {
		for _, l := range logs {
			if l.Here() {
				out = append(out, roomID(l.ID))
			}
		}
	})
	return object{"joined_rooms": out}, nil
}

// everybody is the user and the others.
func (s *Server) everybody(l *chat.Log) []chat.Person {
	me, _ := s.Stream.House.Me()
	return append([]chat.Person{me}, slices.DeleteFunc(slices.Clone(l.People), func(p chat.Person) bool { return p.ID == me.ID })...)
}

func (s *Server) stateEvents(l *chat.Log) []object {
	var out []object
	add := func(kind, key, sender string, content object) {
		b, _ := json.Marshal(content)
		sum := sha256.Sum256([]byte(l.ID + "\x00" + kind + "\x00" + key + "\x00" + string(b)))
		out = append(out, object{
			"type": kind, "state_key": key, "sender": sender, "content": content, "room_id": roomID(l.ID),
			"event_id": "$state-" + hex.EncodeToString(sum[:12]), "origin_server_ts": 0,
		})
	}
	me := s.me()
	add("m.room.create", "", me, object{"creator": me, "room_version": "10"})
	for _, p := range s.everybody(l) {
		add("m.room.member", userID(p.ID), userID(p.ID), object{"membership": "join", "displayname": p.Name, "is_direct": l.Direct})
	}
	for _, p := range l.Former {
		add("m.room.member", userID(p.ID), userID(p.ID), object{"membership": "leave"})
	}
	may := func(yes bool, level int) int {
		if yes {
			return 0
		}
		return level
	}
	add("m.room.power_levels", "", me, object{
		"users": object{me: map[bool]int{true: 50, false: 0}[l.Owner]}, "users_default": 0, "events_default": may(l.MayWrite, 100), "state_default": 100,
		"events": object{"m.room.redaction": 0, "m.reaction": 100}, "redact": 50, "invite": 100, "kick": 100, "ban": 100, "notifications": object{"room": 100},
	})
	add("m.room.join_rules", "", me, object{"join_rule": "invite"})
	add("m.room.history_visibility", "", me, object{"history_visibility": "shared"})
	add("m.room.guest_access", "", me, object{"guest_access": "forbidden"})
	if !l.Direct {
		add("m.room.name", "", me, object{"name": l.Name})
		add("m.room.topic", "", me, object{"topic": l.About}) // also if there is none any more
	}
	return out
}

func (s *Server) state(r request) (any, error) {
	l, err := s.room(r)
	return s.stateEvents(&l), err
}

func (s *Server) stateOf(r request) (any, error) {
	l, err := s.room(r)
	if err != nil {
		return nil, err
	}
	for _, e := range s.stateEvents(&l) {
		if e["type"] == r.PathValue("kind") && e["state_key"] == r.PathValue("key") {
			return e["content"], nil
		}
	}
	return nil, unknown("the room has no such setting")
}

func (s *Server) members(r request) (any, error) {
	l, err := s.room(r)
	if err != nil {
		return nil, err
	}
	return object{"chunk": slices.DeleteFunc(s.stateEvents(&l), func(e object) bool { return e["type"] != "m.room.member" })}, nil
}

func (s *Server) joinedMembers(r request) (any, error) {
	l, err := s.room(r)
	out := object{}
	for _, p := range s.everybody(&l) {
		out[userID(p.ID)] = object{"display_name": p.Name}
	}
	return object{"joined": out}, err
}

// Messages

func eventID(key string, what int) string { return "$" + chat.Name(key, what) }

func goneID(key string, what int) string { return "$" + chat.GoneName(key, what) }

func keyOf(event string) (key string, what int) {
	return chat.ParseName(strings.TrimPrefix(event, "$"))
}

func mediaID(ref string) string { return "f" + base64.RawURLEncoding.EncodeToString([]byte(ref)) }

// show is an event for programs, or nil if it says nothing to them.
func (s *Server) show(l *chat.Log, e chat.Event, device string) object {
	if e.What != chat.Text && e.What != chat.Gone && e.What < 0 {
		return nil
	}
	id := eventID(e.Key, e.What)
	if e.What == chat.Gone {
		id = goneID(e.Key, e.Of)
	}
	out := object{"event_id": id, "room_id": roomID(l.ID), "sender": s.me(), "type": "m.room.message"}
	if e.What == chat.Gone {
		of := eventID(e.Key, e.Of)
		out["sender"] = userID(e.By.ID)
		out["type"], out["redacts"], out["content"], out["origin_server_ts"] = "m.room.redaction", of, object{"redacts": of}, time.Now().UnixMilli()
		return out
	}
	m, ok := s.Stream.House.Message(l.ID, e.Key)
	if !ok || e.What >= len(m.Files) { // deleted
		out["content"], out["origin_server_ts"] = object{}, 0
		out["unsigned"] = object{"redacted_because": object{"type": "m.room.redaction", "sender": s.me(), "content": object{}, "event_id": goneID(e.Key, e.What), "redacts": id, "origin_server_ts": 0}}
		return out
	}
	out["sender"], out["origin_server_ts"] = userID(m.Author.ID), m.Time.UnixMilli()
	c := object{"msgtype": "m.text", "body": m.Plain}
	if e.What >= 0 {
		f := m.Files[e.What]
		kind := "m.file"
		info := object{"mimetype": f.Kind, "size": f.Size}
		url := "mxc://" + Domain + "/" + mediaID(f.Ref)
		switch {
		case f.Picture:
			kind, info["thumbnail_url"], info["thumbnail_info"] = "m.image", url, object{"mimetype": "image/jpeg"}
		case strings.HasPrefix(f.Kind, "video/"):
			kind = "m.video"
		case strings.HasPrefix(f.Kind, "audio/"):
			kind = "m.audio"
		}
		c = object{"msgtype": kind, "body": f.Name, "filename": f.Name, "url": url, "info": info}
	} else if m.HTML != "" {
		c["format"], c["formatted_body"] = "org.matrix.custom.html", m.HTML
	}
	if first, known := l.First(m.Answers); known && m.Answers != "" && e.What <= 0 {
		c["m.relates_to"] = object{"m.in_reply_to": object{"event_id": eventID(m.Answers, first)}}
	}
	out["content"] = c
	s.mu.Lock()
	txn, ok := strings.CutPrefix(s.by[id], device+"\x00")
	s.mu.Unlock()
	if ok && device != "" {
		out["unsigned"] = object{"transaction_id": txn}
	}
	return out
}

func (s *Server) showAll(l *chat.Log, list []chat.Event, device string) []object {
	out := []object{}
	for _, e := range list {
		if x := s.show(l, e, device); x != nil {
			out = append(out, x)
		}
	}
	return out
}

func (s *Server) event(r request) (any, error) {
	l, err := s.room(r)
	if err != nil {
		return nil, err
	}
	i := find(&l, r.PathValue("event"))
	if i < 0 {
		return nil, unknown("that message is gone")
	}
	return s.show(&l, l.Events[i], r.device), nil
}

func find(l *chat.Log, event string) int {
	key, what := keyOf(event)
	return slices.IndexFunc(l.Events, func(e chat.Event) bool { return e.Key == key && e.What == what && key != "" })
}

func (s *Server) context(r request) (any, error) {
	l, err := s.room(r)
	if err != nil {
		return nil, err
	}
	i := find(&l, r.PathValue("event"))
	if i < 0 {
		return nil, unknown("that message is gone")
	}
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil {
		n = 10
	}
	n = max(1, min(n, page)) / 2
	from, to := max(0, i-n), min(len(l.Events), i+1+n)
	before := s.showAll(&l, l.Events[from:i], r.device)
	slices.Reverse(before)
	return object{
		"event": s.show(&l, l.Events[i], r.device), "events_before": before, "events_after": s.showAll(&l, l.Events[i+1:to], r.device),
		"start": s.place(from), "end": s.place(to), "state": s.stateEvents(&l),
	}, nil
}

// place is a position in one room's list; the token of sync is a position in all.
func (s *Server) place(i int) string { return "p" + s.boot + "_" + strconv.Itoa(i) }

func (s *Server) token(pos int) string { return "s" + s.boot + "_" + strconv.Itoa(pos) }

func (s *Server) number(token string, kind byte) (int, bool) {
	if token == "" || token[0] != kind {
		return 0, false
	}
	boot, n, _ := strings.Cut(token[1:], "_")
	i, err := strconv.Atoi(n)
	return i, err == nil && i >= 0 && boot == s.boot
}

func (s *Server) messages(r request) (any, error) {
	l, err := s.room(r)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("limit"))
	if n < 1 || n > 200 {
		n = page
	}
	back := q.Get("dir") != "f"
	at, ok := s.number(q.Get("from"), 'p')
	if pos, all := s.number(q.Get("from"), 's'); all {
		at, ok = slices.IndexFunc(l.Events, func(e chat.Event) bool { return e.Pos > pos }), true
		if at < 0 {
			at = len(l.Events)
		}
	}
	if !ok {
		at = 0
		if back {
			at = len(l.Events)
		}
	}
	at = min(at, len(l.Events))
	out := object{"start": s.place(at), "state": []any{}}
	var list []chat.Event
	if back {
		from := max(0, at-n)
		list = slices.Clone(l.Events[from:at])
		slices.Reverse(list)
		if from > 0 {
			out["end"] = s.place(from)
		}
	} else {
		to := min(len(l.Events), at+n)
		list = l.Events[at:to]
		if to < len(l.Events) {
			out["end"] = s.place(to)
		}
	}
	out["chunk"] = s.showAll(&l, list, r.device)
	return out, nil
}

// Sync

func (s *Server) sync(r request) (any, error) {
	q := r.URL.Query()
	since, known := s.number(q.Get("since"), 's')
	wait, _ := strconv.Atoi(q.Get("timeout"))
	end := time.NewTimer(min(time.Duration(wait)*time.Millisecond, mostWait))
	defer end.Stop()
	for {
		s.mu.Lock()
		keyed, poke := s.keyed[r.device], s.poke
		delete(s.keyed, r.device)
		s.mu.Unlock()
		var rooms []chat.Log
		pos, direct := 0, false
		wake := s.Stream.Look(func(logs []*chat.Log, now int) {
			pos = now
			for _, l := range logs {
				if !known && l.Here() || known && len(l.Events) > 0 && l.Events[len(l.Events)-1].Pos > since {
					rooms = append(rooms, l.Copy())
				}
			}
		})
		if len(rooms) > 0 || !known || keyed {
			s.saying.RLock()
			s.saying.RUnlock() //lint:ignore SA2001 it only waits
			join, leave := object{}, object{}
			for i := range rooms {
				l, full := &rooms[i], !known
				from := 0
				if known {
					from = slices.IndexFunc(l.Events, func(e chat.Event) bool { return e.Pos > since })
				}
				if !l.Here() {
					leave[roomID(l.ID)] = object{"timeline": object{"events": []any{}}, "state": object{"events": []object{{
						"type": "m.room.member", "state_key": s.me(), "sender": s.me(), "content": object{"membership": "leave"}, "room_id": roomID(l.ID),
						"event_id": fmt.Sprintf("$left-%s-%d", s.boot, l.Events[len(l.Events)-1].Pos), "origin_server_ts": time.Now().UnixMilli(),
					}}}}
					continue
				}
				fresh := l.Events[from:]
				changed := false
				for _, e := range fresh {
					full = full || e.What == chat.Joined
					changed = changed || e.What == chat.Changed
				}
				most := page
				if full {
					most = first
				}
				start := max(from, l.Latest(most))
				limited := start > from
				fresh = l.Events[start:]
				x := object{
					"timeline":             object{"events": s.showAll(l, fresh, r.device), "limited": limited || full, "prev_batch": s.place(len(l.Events) - len(fresh))},
					"state":                object{"events": []any{}},
					"ephemeral":            object{"events": []any{}},
					"account_data":         object{"events": []any{}},
					"unread_notifications": object{"notification_count": l.Unread, "highlight_count": 0},
				}
				if full || changed {
					x["state"] = object{"events": s.stateEvents(l)}
					heroes := []string{}
					for _, p := range s.everybody(l)[1:] {
						if heroes = append(heroes, userID(p.ID)); len(heroes) == 5 {
							break
						}
					}
					n := len(s.everybody(l))
					x["summary"] = object{"m.heroes": heroes, "m.joined_member_count": n, "m.invited_member_count": 0}
					if last, ok := l.Last(l.Read); ok && l.Read != "" {
						id := eventID(l.Read, last)
						x["ephemeral"] = object{"events": []object{{"type": "m.receipt", "content": object{id: object{"m.read": object{s.me(): object{"ts": time.Now().UnixMilli()}}}}}}}
						x["account_data"] = object{"events": []object{{"type": "m.fully_read", "content": object{"event_id": id}}}}
					}
				}
				direct = direct || full && l.Direct
				join[roomID(l.ID)] = x
			}
			data := []object{}
			if !known || direct {
				data = append(data, object{"type": "m.direct", "content": s.direct()})
			}
			if !known {
				data = append(data, object{"type": "m.push_rules", "content": object{"global": object{}}})
				s.mu.Lock()
				for k, v := range s.data(r.device) {
					if room, kind, _ := strings.Cut(k, "\x00"); room == "" && kind != "m.direct" && kind != "m.push_rules" {
						data = append(data, object{"type": kind, "content": v})
					}
				}
				s.mu.Unlock()
			}
			return s.synced(pos, object{"join": join, "leave": leave, "invite": object{}, "knock": object{}}, data, keyed), nil
		}
		select {
		case <-wake:
		case <-poke:
		case <-end.C:
			return s.synced(pos, object{"join": object{}, "leave": object{}, "invite": object{}, "knock": object{}}, []object{}, false), nil
		case <-r.Context().Done():
			return nil, errors.New("gone")
		case <-s.done:
			return nil, problem{503, "M_UNKNOWN", "PersonalSync stops"}
		}
	}
}

func (s *Server) synced(pos int, rooms object, data []object, keyed bool) object {
	changed := []string{}
	if keyed {
		changed = append(changed, s.me())
	}
	return object{
		"next_batch": s.token(pos), "rooms": rooms, "account_data": object{"events": data}, "presence": object{"events": []any{}},
		"to_device": object{"events": []any{}}, "device_lists": object{"changed": changed, "left": []any{}}, "device_one_time_keys_count": object{"signed_curve25519": 50},
	}
}

// Writing

func (s *Server) send(r request) (any, error) {
	l, err := s.room(r)
	if err != nil {
		return nil, err
	}
	txn := r.device + "\x00" + r.PathValue("txn")
	again := l.ID + "\x00" + txn
	if kind := r.PathValue("kind"); kind != "m.room.message" {
		return nil, forbidden("only messages and files can be sent here, not " + kind)
	}
	var q struct {
		Type     string `json:"msgtype"`
		Body     string
		Filename string
		URL      string
		Relates  struct {
			Kind  string `json:"rel_type"`
			Event string `json:"event_id"`
			Reply struct {
				Event string `json:"event_id"`
			} `json:"m.in_reply_to"`
		} `json:"m.relates_to"`
	}
	if err := r.body(&q); err != nil {
		return nil, err
	}
	if q.Relates.Kind == "m.replace" {
		return nil, forbidden("messages cannot be changed afterwards; delete it and write another")
	}
	answers := ""
	if e := q.Relates.Reply.Event; e != "" {
		answers, _ = keyOf(e)
		q.Body = withoutQuote(q.Body)
	} else if q.Relates.Kind == "m.thread" {
		answers, _ = keyOf(q.Relates.Event)
	}
	text, what := q.Body, chat.Text
	s.saying.Lock()
	defer s.saying.Unlock()
	s.mu.Lock()
	old := s.sent[again]
	s.mu.Unlock()
	if old != "" {
		return object{"event_id": old}, nil
	}
	var files []post.File
	file := ""
	switch q.Type {
	case "m.text", "m.notice":
	case "m.emote":
		text = "*" + q.Body + "*"
	case "m.image", "m.video", "m.audio", "m.file":
		id, _ := strings.CutPrefix(q.URL, "mxc://"+Domain+"/")
		s.mu.Lock()
		u, ok := s.uploads[id]
		s.mu.Unlock()
		if !ok {
			return nil, unknown("that file was not uploaded")
		}
		if text = ""; q.Filename != "" && q.Filename != q.Body {
			text = q.Body // a caption
		} else {
			what = 0
			u.Name = q.Body
		}
		if q.Filename != "" {
			u.Name = q.Filename
		}
		files, file = []post.File{u.File}, id
	default:
		return nil, forbidden("that cannot be sent here")
	}
	key, err := s.Stream.House.Say(l.ID, text, answers, files)
	if err != nil {
		return nil, forbidden(err.Error())
	}
	id := eventID(key, what)
	s.mu.Lock()
	if len(s.sent) > 10000 {
		clear(s.sent)
		clear(s.by)
	}
	s.sent[again], s.by[id] = id, txn
	if u, ok := s.uploads[file]; ok {
		u.sent = true
		s.uploads[file] = u
	}
	s.mu.Unlock()
	s.Stream.Refresh()
	return object{"event_id": id}, nil
}

// withoutQuote leaves out what older programs put in front of an answer.
func withoutQuote(s string) string {
	if !strings.HasPrefix(s, "> <@") && !strings.HasPrefix(s, "> * <@") {
		return s
	}
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.HasPrefix(lines[0], ">") {
		lines = lines[1:]
	}
	return strings.TrimPrefix(strings.Join(lines, "\n"), "\n")
}

func (s *Server) redact(r request) (any, error) {
	l, err := s.room(r)
	if err != nil {
		return nil, err
	}
	key, what := keyOf(r.PathValue("event"))
	if _, here := s.Stream.House.Message(l.ID, key); !here && find(&l, r.PathValue("event")) >= 0 {
		return object{"event_id": goneID(key, what)}, nil // it went with another part of the message, or is asked for again
	}
	if err := s.Stream.House.Unsay(l.ID, key); err != nil {
		return nil, forbidden(err.Error())
	}
	s.Stream.Refresh()
	return object{"event_id": goneID(key, what)}, nil
}

func (s *Server) receipt(r request) (any, error) { return s.read(r, r.PathValue("event")) }

func (s *Server) markers(r request) (any, error) {
	var q struct {
		Read    string `json:"m.read"`
		Private string `json:"m.read.private"`
		Fully   string `json:"m.fully_read"`
	}
	if err := r.body(&q); err != nil {
		return nil, err
	}
	for _, e := range []string{q.Read, q.Private, q.Fully} {
		if e != "" {
			return s.read(r, e)
		}
	}
	return object{}, nil
}

func (s *Server) read(r request, event string) (any, error) {
	l, err := s.room(r)
	if err != nil {
		return nil, err
	}
	if key, _ := keyOf(event); key != "" {
		if err := s.Stream.House.ReadUpTo(l.ID, key); err != nil {
			s.Log.Debug("cannot note what was read", "err", err)
		}
		s.Stream.Refresh()
	}
	return object{}, nil
}

// Files

func (s *Server) upload(r request) (any, error) {
	b, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, mostUpload))
	if err != nil {
		return nil, problem{413, "M_TOO_LARGE", "that file is too large"}
	}
	name := r.URL.Query().Get("filename")
	if name == "" {
		name = "file"
	}
	id := "u" + rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	size := len(b)
	for k, u := range s.uploads {
		if time.Since(u.at) > uploadLife {
			delete(s.uploads, k)
			continue
		}
		size += len(u.Data)
	}
	for k, u := range s.uploads {
		if size > 2*mostUpload && u.sent {
			delete(s.uploads, k)
			size -= len(u.Data)
		}
	}
	if size > 2*mostUpload {
		return nil, problem{429, "M_LIMIT_EXCEEDED", "send the other files first"}
	}
	s.uploads[id] = upload{post.File{Name: name, Kind: r.Header.Get("Content-Type"), Data: b}, time.Now(), false}
	return object{"content_uri": "mxc://" + Domain + "/" + id}, nil
}

func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	if _, err := s.device(r); err != nil {
		answer(w, nil, err)
		return
	}
	id := r.PathValue("id")
	h := w.Header()
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; media-src 'self'; object-src 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	small := strings.Contains(r.URL.Path, "/thumbnail/")
	s.mu.Lock()
	u, uploaded := s.uploads[id]
	s.mu.Unlock()
	if uploaded {
		h.Set("Content-Type", safeKind(u.Kind))
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": u.Name}))
		io.Copy(w, bytes.NewReader(u.Data))
		return
	}
	code, ok := strings.CutPrefix(id, "f")
	ref, err := base64.RawURLEncoding.DecodeString(code)
	if !ok || err != nil {
		answer(w, nil, unknown("that file is gone"))
		return
	}
	if small {
		b, err := s.Stream.House.Look(string(ref))
		if err != nil {
			answer(w, nil, unknown(err.Error()))
			return
		}
		h.Set("Content-Type", "image/jpeg")
		w.Write(b)
		return
	}
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment")
	o := &started{w: w}
	if err := s.Stream.House.File(string(ref), o); err != nil && !o.yes {
		h.Del("Content-Disposition")
		answer(w, nil, unknown(err.Error()))
	}
}

type started struct {
	w   io.Writer
	yes bool
}

func (s *started) Write(b []byte) (int, error) {
	s.yes = true
	return s.w.Write(b)
}

// safeKind is a type that no browser runs.
func safeKind(s string) string {
	t, _, err := mime.ParseMediaType(s)
	if err == nil && (strings.HasPrefix(t, "image/") && t != "image/svg+xml" || strings.HasPrefix(t, "video/") || strings.HasPrefix(t, "audio/")) {
		return t
	}
	return "application/octet-stream"
}
