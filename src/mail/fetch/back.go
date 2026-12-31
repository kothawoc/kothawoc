package fetch

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"personalsync/disk"
	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/store"
)

// Sending changes back to the provider, for accounts where the user wants it.
//
// For each message this device remembers where it is there, and what it was like here
// when both were the same. What differs from that later is a change by the user.
// Every device with the account does this. Doing it twice does no harm, as a
// message that is not where it was is left alone.
//
// Nothing is deleted for good at the provider: what is deleted here goes to the
// trash there. Before anything is done to a message its header is compared.

// place is where a message is at the provider, and what is known there.
type place struct {
	Folder   string `json:"f"`
	Validity uint32 `json:"v"`
	UID      uint32 `json:"u"`
	Head     string `json:"h"` // hash of the header there

	State   string `json:"s"` // hash of the state file here
	Local   string `json:"l"` // folder here
	Flags   string `json:"g"` // letters from marks
	Message string `json:"m"`
}

type places struct {
	of      map[string]*place // by state file
	changed bool
	boxes   []*imap.ListData // the provider's folders
}

// marks are the flags that are sent back.
var marks = []struct {
	letter string
	flag   imap.Flag
}{{"S", imap.FlagSeen}, {"A", imap.FlagAnswered}, {"F", imap.FlagFlagged}, {"W", imap.FlagForwarded}}

func letters(flags []string) (out string) {
	for _, m := range marks {
		if slices.ContainsFunc(flags, func(f string) bool { return strings.EqualFold(f, string(m.flag)) }) {
			out += m.letter
		}
	}
	return out
}

func placesFile(a account.Account) string { return "places-" + a.ID() + ".json" }

func (f *Fetcher) loadPlaces(a account.Account) (*places, error) {
	pl := &places{of: map[string]*place{}}
	b, err := disk.ReadFile(f.Progress, placesFile(a))
	if errors.Is(err, fs.ErrNotExist) {
		return pl, nil
	} else if err != nil {
		return nil, err
	}
	if json.Unmarshal(b, &pl.of) != nil || pl.of == nil {
		pl.of = map[string]*place{} // damaged. What it had is not sent back any more
	}
	return pl, nil
}

func (f *Fetcher) savePlaces(a account.Account, pl *places) error {
	if pl == nil || !pl.changed {
		return nil
	}
	b, err := json.Marshal(pl.of)
	if err == nil {
		err = disk.Put(f.Progress, ".", placesFile(a), b)
	}
	if err == nil {
		pl.changed = false
	}
	return err
}

func short(h store.Hash) string { return fmt.Sprintf("%x", h[:8]) }

// note remembers where a message is. What it is like here now counts as known
// there, so changes from before are not sent.
func (f *Fetcher) note(pl *places, key string, folder string, validity uint32, uid imap.UID, header []byte) {
	if pl == nil {
		return
	}
	if p := pl.of[key]; p != nil {
		if p.Folder == folder && (p.Validity != validity || p.UID != uint32(uid)) {
			p.Validity, p.UID, pl.changed = validity, uint32(uid), true
		}
		return
	}
	p := &place{Folder: folder, Validity: validity, UID: uint32(uid), Head: mail.HeaderHash(header)}
	if f.same(p, key) {
		pl.of[key], pl.changed = p, true
	}
}

// same makes the message here what is known there. It reports false if it is not here.
func (f *Fetcher) same(p *place, key string) bool {
	s, r, ok := mail.StateOf(f.Files, key)
	if ok {
		p.State, p.Local, p.Flags, p.Message = short(r.Hash), s.Folder, letters(s.Flags), s.Message
	}
	return ok
}

// differ returns the messages that were changed here.
func (f *Fetcher) differ(pl *places) (out []string) {
	if pl == nil {
		return nil
	}
	for key, p := range pl.of {
		if r, ok := f.Files.Stat(key); !ok || short(r.Hash) != p.State {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// todo is what to do with one message.
type todo struct {
	key    string
	place  *place
	header []byte
	date   time.Time
	flags  string // wanted
	target string // folder there to move to, if any
	gone   bool
}

// back sends the user's changes to the provider. It reports whether there were any,
// as another folder is selected then.
func (f *Fetcher) back(c *imapclient.Client, a account.Account, pl *places, log *slog.Logger) (bool, error) {
	keys := f.differ(pl)
	if len(keys) == 0 {
		return false, nil
	}
	pl.boxes = nil
	defer func() {
		if err := f.savePlaces(a, pl); err != nil {
			log.Warn("cannot remember where mail is", "err", err)
		}
	}()
	keys = f.follow(pl, keys)
	gone := 0
	for _, key := range keys {
		if _, ok := f.Files.Stat(key); !ok {
			gone++
		}
	}
	if gone > 50 && gone > len(pl.of)/2 {
		// More likely a mishap than what the user wants.
		log.Warn("very many messages were deleted here at once, so they stay at the provider", "messages", gone)
		keys = slices.DeleteFunc(keys, func(key string) bool {
			_, ok := f.Files.Stat(key)
			if !ok {
				delete(pl.of, key)
				pl.changed = true
			}
			return !ok
		})
	}
	folders := map[string][]todo{}
	for _, key := range keys {
		p := pl.of[key]
		t := todo{key: key, place: p, flags: p.Flags}
		if s, r, ok := mail.StateOf(f.Files, key); ok {
			if r.Modified < a.Back { // from before the user wanted this, by another device
				f.same(p, key)
				pl.changed = true
				continue
			}
			t.flags = letters(s.Flags)
			if s.Folder != p.Local {
				to, err := f.boxFor(c, a, pl, s.Folder)
				if err != nil {
					return true, err
				}
				t.target = to
			}
		} else if r, there := f.Files.Stat(key); there {
			p.State, pl.changed = short(r.Hash), true // it cannot be read
			continue
		} else {
			t.gone = true
			var err error
			if t.target, err = f.special(c, pl, imap.MailboxAttrTrash); err != nil {
				return true, err
			}
		}
		if t.target == p.Folder {
			t.target = ""
		}
		folders[p.Folder] = append(folders[p.Folder], t)
	}
	var failed error
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		for part := range slices.Chunk(folders[folder], headerBatch) {
			if err := f.backFolder(c, a, pl, folder, part, log); err != nil {
				var no *imap.Error
				if !errors.As(err, &no) {
					return true, err
				}
				failed = errors.Join(failed, fmt.Errorf("folder %s: %w", folder, err))
				break
			}
		}
	}
	return true, failed
}

// follow finds messages that a program has moved by copying and deleting. They have
// other state files then.
func (f *Fetcher) follow(pl *places, keys []string) []string {
	lost := map[string]string{} // key by message
	for _, key := range keys {
		if _, ok := f.Files.Stat(key); !ok {
			lost[pl.of[key].Message] = key
		}
	}
	if len(lost) == 0 {
		return keys
	}
	for key, message := range mail.Messages(f.Files) {
		old := lost[message]
		if old == "" || pl.of[key] != nil {
			continue
		}
		delete(lost, message)
		pl.of[key], pl.changed = pl.of[old], true
		delete(pl.of, old)
		keys[slices.Index(keys, old)] = key
	}
	return keys
}

func (f *Fetcher) backFolder(c *imapclient.Client, a account.Account, pl *places, folder string, list []todo, log *slog.Logger) error {
	sel, err := c.Select(folder, nil).Wait()
	if err != nil {
		return err
	}
	byUID := map[imap.UID]*todo{}
	var all imap.UIDSet
	for i, t := range list {
		if t.place.Validity != sel.UIDValidity {
			delete(pl.of, t.key) // the numbers have no meaning any more
			pl.changed = true
			continue
		}
		byUID[imap.UID(t.place.UID)] = &list[i]
		all.AddNum(imap.UID(t.place.UID))
	}
	if len(byUID) == 0 {
		return nil
	}
	section := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, Peek: true}
	found, err := c.Fetch(all, &imap.FetchOptions{UID: true, InternalDate: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return err
	}
	ready := map[imap.UID]*todo{}
	for _, m := range found {
		t := byUID[m.UID]
		if h := m.FindBodySection(section); t != nil && mail.HeaderHash(h) == t.place.Head {
			t.header, t.date = h, m.InternalDate
			ready[m.UID] = t
		}
	}
	for uid, t := range byUID {
		if ready[uid] == nil { // moved or deleted there, or by another device
			delete(pl.of, t.key)
			pl.changed = true
		}
	}

	// Flags first, as they go along with a move.
	flags := map[string]imap.UIDSet{} // by "+S" and the like
	for uid, t := range ready {
		for _, m := range marks {
			is, was := strings.Contains(t.flags, m.letter), strings.Contains(t.place.Flags, m.letter)
			if is != was {
				k := "-" + m.letter
				if is {
					k = "+" + m.letter
				}
				set := flags[k]
				set.AddNum(uid)
				flags[k] = set
			}
		}
	}
	for k, set := range flags {
		op := imap.StoreFlagsAdd
		if k[0] == '-' {
			op = imap.StoreFlagsDel
		}
		i := slices.IndexFunc(marks, func(m struct {
			letter string
			flag   imap.Flag
		}) bool {
			return m.letter == k[1:]
		})
		if err := c.Store(set, &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{marks[i].flag}}, nil).Close(); err != nil {
			return err
		}
	}

	moves := map[string][]imap.UID{}
	for uid, t := range ready {
		if t.target != "" {
			moves[t.target] = append(moves[t.target], uid)
		} else if t.gone {
			delete(pl.of, t.key) // it is in the trash there, or there is none
			pl.changed = true
		} else if f.same(t.place, t.key) {
			pl.changed = true
		}
	}
	if len(moves) > 0 && !c.Caps().Has(imap.CapMove) && !c.Caps().Has(imap.CapUIDPlus) {
		// Without these, other messages that are marked as deleted would go too.
		log.Warn("the provider's server cannot move messages safely, so they stay where they are")
		for _, uids := range moves {
			for _, uid := range uids {
				f.settle(pl, ready[uid])
			}
		}
		moves = nil
	}
	for to, uids := range moves {
		slices.Sort(uids)
		var set imap.UIDSet
		for _, uid := range uids {
			set.AddNum(uid)
			if err := f.expect(a, to, ready[uid]); err != nil {
				return err
			}
		}
		data, err := c.Move(set, to).Wait()
		if err != nil {
			return err
		}
		log.Info("moved mail at the provider", "from", folder, "to", to, "messages", len(uids))
		now := pairs(data)
		for _, uid := range uids {
			t := ready[uid]
			if n := now[uid]; n != 0 && !t.gone {
				t.place.Folder, t.place.Validity, t.place.UID = to, data.UIDValidity, uint32(n)
				f.settle(pl, t)
			} else {
				delete(pl.of, t.key)
			}
			pl.changed = true
		}
	}
	return nil
}

func (f *Fetcher) settle(pl *places, t *todo) {
	pl.changed = true
	if t.gone || !f.same(t.place, t.key) {
		delete(pl.of, t.key)
	}
}

func pairs(d *imapclient.MoveData) map[imap.UID]imap.UID {
	from, ok1 := d.SourceUIDs.(imap.UIDSet)
	to, ok2 := d.DestUIDs.(imap.UIDSet)
	if !ok1 || !ok2 {
		return nil
	}
	x, ok1 := from.Nums()
	y, ok2 := to.Nums()
	if !ok1 || !ok2 || len(x) != len(y) {
		return nil
	}
	out := map[imap.UID]imap.UID{}
	for i := range x {
		out[x[i]] = y[i]
	}
	return out
}

// expect makes sure that a message is not fetched again from the folder that it is
// moved to, by any device.
func (f *Fetcher) expect(a account.Account, to string, t *todo) error {
	i := slices.IndexFunc(a.Folders, func(x account.Folder) bool { return x.Remote == to })
	if i < 0 {
		return nil
	}
	return mail.Never(f.Files, key(a, to, t.header), mail.State{Message: t.place.Message, Folder: a.Folders[i].Local, Received: t.date})
}

// boxFor finds the provider's folder for one here. Without one it returns "".
func (f *Fetcher) boxFor(c *imapclient.Client, a account.Account, pl *places, local string) (string, error) {
	for _, x := range a.Folders {
		if x.Local == local {
			return x.Remote, nil
		}
	}
	for _, use := range mail.Uses(f.Files, local) {
		attr := map[string]imap.MailboxAttr{mail.Trash: imap.MailboxAttrTrash, mail.Junk: imap.MailboxAttrJunk, mail.Archive: imap.MailboxAttrArchive, mail.Sent: imap.MailboxAttrSent}[use]
		if attr == "" {
			continue
		}
		box, err := f.special(c, pl, attr)
		if box == "" && attr == imap.MailboxAttrArchive && err == nil {
			box, err = f.special(c, pl, imap.MailboxAttrAll) // where Gmail has it
		}
		if box != "" || err != nil {
			return box, err
		}
	}
	list, err := f.list(c, pl)
	for _, b := range list {
		name := b.Mailbox
		if b.Delim != 0 {
			name = strings.ReplaceAll(name, string(b.Delim), "/")
		}
		if strings.EqualFold(name, local) {
			return b.Mailbox, err
		}
	}
	return "", err
}

// usual are the names of folders at servers that do not say what they are for.
var usual = map[imap.MailboxAttr][]string{
	imap.MailboxAttrTrash:   {"Trash", "Deleted Items", "Deleted Messages", "Deleted", "Bin"},
	imap.MailboxAttrJunk:    {"Junk", "Spam", "Junk E-mail", "Bulk Mail"},
	imap.MailboxAttrArchive: {"Archive", "Archives"},
	imap.MailboxAttrSent:    {"Sent", "Sent Items", "Sent Messages"},
}

func (f *Fetcher) special(c *imapclient.Client, pl *places, attr imap.MailboxAttr) (string, error) {
	list, err := f.list(c, pl)
	for _, b := range list {
		if slices.ContainsFunc(b.Attrs, func(x imap.MailboxAttr) bool { return strings.EqualFold(string(x), string(attr)) }) {
			return b.Mailbox, err
		}
	}
	for _, name := range usual[attr] {
		for _, b := range list {
			last := b.Mailbox
			if b.Delim != 0 { // some have all below the inbox
				last = last[strings.LastIndex(last, string(b.Delim))+1:]
			}
			if strings.EqualFold(last, name) {
				return b.Mailbox, err
			}
		}
	}
	return "", err
}

func (f *Fetcher) list(c *imapclient.Client, pl *places) ([]*imap.ListData, error) {
	if pl.boxes != nil {
		return pl.boxes, nil
	}
	var o *imap.ListOptions
	if c.Caps().Has(imap.CapSpecialUse) && c.Caps().Has(imap.CapListExtended) {
		o = &imap.ListOptions{ReturnSpecialUse: true}
	}
	list, err := c.List("", "*", o).Collect()
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(b *imap.ListData) bool {
		return slices.Contains(b.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(b.Attrs, imap.MailboxAttrNonExistent)
	})
	slices.SortFunc(list, func(a, b *imap.ListData) int { return cmp.Compare(a.Mailbox, b.Mailbox) })
	pl.boxes = list
	return list, nil
}
