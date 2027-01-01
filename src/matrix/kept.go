package matrix

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
)

// Programs store settings on the server, and the public keys for their encryption.
// There is nothing to encrypt here, but some do not start without. Each program only
// sees its own, as it would otherwise ask the user to confirm it with another one.

const (
	mostKept    = 20   // programs
	mostKeptIn  = 2000 // settings of one
	mostKeptOld = 180 * 24 * time.Hour
)

// Kept is what one program stored.
type Kept struct {
	Used    time.Time                  `json:"used"`
	Data    map[string]json.RawMessage `json:"data,omitempty"`    // by room, or "", a zero byte, and the kind
	Keys    map[string]any             `json:"keys,omitempty"`    // of the device
	Signing map[string]map[string]any  `json:"signing,omitempty"` // such as "master_key"
	Backup  map[string]any             `json:"backup,omitempty"`
}

// of is what a program stored. s.mu is held.
func (s *Server) of(device string) *Kept {
	if k := s.kept[device]; k != nil {
		return k
	}
	return &Kept{}
}

// data is what a program stored, and that it need not offer a backup of keys.
func (s *Server) data(device string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{
		"\x00m.org.matrix.custom.backup_disabled": json.RawMessage(`{"disabled":true}`),
		"\x00io.element.recovery":                 json.RawMessage(`{"enabled":false}`),
	}
	maps.Copy(out, s.of(device).Data)
	return out
}

// change lets f change that.
func (s *Server) change(device string, f func(*Kept)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.kept[device]
	if k == nil {
		k = &Kept{Data: map[string]json.RawMessage{}, Signing: map[string]map[string]any{}}
		s.kept[device] = k
	}
	if k.Data == nil {
		k.Data = map[string]json.RawMessage{}
	}
	if k.Signing == nil {
		k.Signing = map[string]map[string]any{}
	}
	k.Used = time.Now()
	f(k)
	maps.DeleteFunc(s.kept, func(_ string, k *Kept) bool { return time.Since(k.Used) > mostKeptOld })
	for len(s.kept) > mostKept {
		delete(s.kept, slices.MinFunc(slices.Collect(maps.Keys(s.kept)), func(x, y string) int { return s.kept[x].Used.Compare(s.kept[y].Used) }))
	}
	return s.save()
}

// changeKeys also has the program read its keys again, as it would from others.
func (s *Server) changeKeys(device string, f func(*Kept)) error {
	err := s.change(device, f)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keyed[device] = true
	close(s.poke)
	s.poke = make(chan struct{})
	return err
}

func (s *Server) save() error {
	if s.Keep == nil {
		return nil
	}
	return s.Keep(s.kept)
}

func (s *Server) logout(r request) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.kept, r.device)
	return object{}, s.save()
}

func dataKey(r request) string { return r.PathValue("room") + "\x00" + r.PathValue("kind") }

func (s *Server) load(r request) (any, error) {
	if dataKey(r) == "\x00m.direct" {
		return s.direct(), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.data(r.device)[dataKey(r)]; v != nil {
		return v, nil
	}
	return nil, unknown("nothing was stored")
}

func (s *Server) store(r request) (any, error) {
	var v json.RawMessage
	if err := r.body(&v); err != nil {
		return nil, err
	}
	full := false
	err := s.change(r.device, func(k *Kept) {
		if _, had := k.Data[dataKey(r)]; !had && len(k.Data) >= mostKeptIn {
			full = true
			return
		}
		k.Data[dataKey(r)] = v
	})
	if full {
		return nil, forbidden("there is no space for more settings")
	}
	return object{}, err
}

func (s *Server) uploadKeys(r request) (any, error) {
	var q struct {
		Keys map[string]any `json:"device_keys"`
	}
	if err := r.body(&q); err != nil {
		return nil, err
	}
	answer := object{"one_time_key_counts": object{"signed_curve25519": 50}}
	if q.Keys == nil {
		return answer, nil
	}
	return answer, s.changeKeys(r.device, func(k *Kept) { k.Keys = q.Keys })
}

func (s *Server) queryKeys(r request) (any, error) {
	me := s.me()
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.of(r.device)
	out := object{"failures": object{}, "device_keys": object{me: object{}}}
	if k.Keys != nil {
		out["device_keys"] = object{me: object{r.device: k.Keys}}
	}
	for name, v := range k.Signing {
		out[name+"s"] = object{me: v}
	}
	// What is given is written out after this, so it must be a copy.
	b, err := json.Marshal(out)
	return json.RawMessage(b), err
}

func (s *Server) uploadSigning(r request) (any, error) {
	var q map[string]json.RawMessage
	if err := r.body(&q); err != nil {
		return nil, err
	}
	return object{}, s.changeKeys(r.device, func(k *Kept) {
		for _, name := range []string{"master_key", "self_signing_key", "user_signing_key"} {
			var v map[string]any
			if json.Unmarshal(q[name], &v) == nil && v != nil {
				k.Signing[name] = v
			}
		}
	})
}

// uploadSignatures adds signatures to the keys they are for.
func (s *Server) uploadSignatures(r request) (any, error) {
	var q map[string]map[string]map[string]any
	if err := r.body(&q); err != nil {
		return nil, err
	}
	return object{"failures": object{}}, s.changeKeys(r.device, func(k *Kept) {
		for id, signed := range q[s.me()] {
			if id == r.device && k.Keys != nil {
				addSignatures(k.Keys, signed)
			}
			for _, v := range k.Signing {
				if keys, _ := v["keys"].(map[string]any); keys["ed25519:"+id] != nil {
					addSignatures(v, signed)
				}
			}
		}
	})
}

func addSignatures(to, from map[string]any) {
	more, _ := from["signatures"].(map[string]any)
	all, _ := to["signatures"].(map[string]any)
	if all == nil {
		all = map[string]any{}
		to["signatures"] = all
	}
	for who, l := range more {
		list, _ := l.(map[string]any)
		had, _ := all[who].(map[string]any)
		if had == nil {
			had = map[string]any{}
			all[who] = had
		}
		maps.Copy(had, list)
	}
}

// A backup is for the keys of encrypted rooms. There are none, so it stays empty.

func (s *Server) backup(r request) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.of(r.device).Backup
	if b == nil {
		return nil, unknown("there is no backup")
	}
	out := maps.Clone(b)
	out["version"], out["count"], out["etag"] = "1", 0, "0"
	return out, nil
}

func (s *Server) setBackup(r request) (any, error) {
	var q map[string]any
	if err := r.body(&q); err != nil {
		return nil, err
	}
	maps.DeleteFunc(q, func(k string, _ any) bool { return !strings.HasPrefix(k, "a") }) // algorithm and auth_data
	return object{"version": "1"}, s.change(r.device, func(k *Kept) { k.Backup = q })
}

func (s *Server) noBackup(r request) (any, error) {
	return object{}, s.change(r.device, func(k *Kept) { k.Backup = nil })
}
