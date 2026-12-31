package app

import (
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"personalsync/dav"
	"personalsync/news"
	"personalsync/person"
)

// Sharing calendars and address books with all members of a private group. Which
// members those are is written down with it, as not each of the user's devices
// has the group, but all have to hand out the same.
//
//	groups/shares/<group>.json
//
// Only friends get anything: a member whom the user is not connected to directly
// has no way to ask.

type groupShares struct {
	Gives   map[string]string `json:"gives"` // how, by folder
	Members []person.ID       `json:"members"`
	Former  []person.ID       `json:"former,omitempty"` // they have to be told that it is over
	// Known is when the settings of the group were made that Members are from.
	Known time.Time `json:"known"`
}

// GroupGift is something that a person gets as a member of a group.
type GroupGift struct {
	Group  string `json:"group"` // its title
	Folder string `json:"folder"`
	Level  string `json:"level"`
}

var levels = []string{"", dav.Busy, dav.Read, dav.Full} // each one includes those before

func groupSharesFile(group string) string { return path.Join(groupsDir, "shares", group+".json") }

func (a *App) groupShares(group string) groupShares {
	x := groupShares{}
	a.readJSON(groupSharesFile(group), &x)
	if x.Gives == nil {
		x.Gives = map[string]string{}
	}
	return x
}

// throughGroups is what a person gets as a member, and when that last changed.
func (a *App) throughGroups(id person.ID) (out []GroupGift, changed int64) {
	for _, r := range a.files.List(path.Join(groupsDir, "shares")) {
		name := strings.TrimSuffix(path.Base(r.Path), ".json")
		x := a.groupShares(name)
		member := slices.Contains(x.Members, id)
		if !member && !slices.Contains(x.Former, id) {
			continue
		}
		changed = max(changed, r.Modified)
		if !member {
			continue
		}
		title := name[strings.Index(name, ".")+1:]
		if g, ok := a.news.Group(name); ok && g.Settings.Title != "" {
			title = clean(g.Settings.Title, 100, false)
		}
		for dir, level := range x.Gives {
			out = append(out, GroupGift{title, dir, level})
		}
	}
	slices.SortFunc(out, func(x, y GroupGift) int { return strings.Compare(x.Group+"\x00"+x.Folder, y.Group+"\x00"+y.Folder) })
	return out, changed
}

// othersIn are the members of a group without the user.
func (a *App) othersIn(g news.Group) (out []person.ID) {
	me, _ := a.group.Person()
	if g.Removed || !g.Member(me) || g.Settings.Kind != news.Private {
		return nil
	}
	for _, id := range append([]person.ID{g.Owner}, g.Settings.Members...) {
		if id != me && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func (x *groupShares) set(members []person.ID, known time.Time) (changed bool) {
	for _, id := range x.Members {
		if !slices.Contains(members, id) {
			x.Former, changed = append(x.Former, id), true
		}
	}
	changed = changed || len(members) != len(x.Members)
	x.Members, x.Known = members, known
	x.Former = slices.DeleteFunc(x.Former, func(id person.ID) bool { return slices.Contains(members, id) })
	return changed
}

// giveGroup shares something with those who are in a private group now, or no
// longer if level is "".
func (a *App) giveGroup(name, dir, level string) error {
	x := a.groupShares(name)
	if level == "" {
		if _, ok := x.Gives[dir]; !ok {
			return nil
		}
		delete(x.Gives, dir)
		return a.writeJSON(groupSharesFile(name), x)
	}
	g, here := a.news.Group(name)
	switch {
	case !here || !g.Known:
		return errors.New("this device does not have that group")
	case g.Settings.Kind != news.Private:
		return errors.New("that is only possible in private groups, as anybody can read the others")
	case g.Removed:
		return errors.New("that group was removed")
	}
	if err := a.mayGive(dir, level); err != nil {
		return err
	}
	x.set(a.othersIn(g), g.Changed)
	x.Gives[dir] = level
	return a.writeJSON(groupSharesFile(name), x)
}

func (a *App) endGroupShares(name string) error {
	x := a.groupShares(name)
	if len(x.Gives) == 0 {
		return nil
	}
	x.Gives = map[string]string{}
	return a.writeJSON(groupSharesFile(name), x)
}

// followMembers takes shares from those who are no longer in a group. New members
// get them if it is the user who has added them. In the groups of others the user
// is asked, or those could give away what the user shares.
func (a *App) followMembers() {
	me, ok := a.group.Person()
	if !ok {
		return
	}
	for _, r := range a.files.List(path.Join(groupsDir, "shares")) {
		name := strings.TrimSuffix(path.Base(r.Path), ".json")
		g, here := a.news.Group(name)
		x := a.groupShares(name)
		if !here || !g.Known || g.Changed.Before(x.Known) { // another device knows more
			continue
		}
		now := a.othersIn(g)
		if g.Owner != me {
			now = slices.DeleteFunc(now, func(id person.ID) bool { return !slices.Contains(x.Members, id) })
		}
		if x.set(now, g.Changed) {
			if err := a.writeJSON(groupSharesFile(name), x); err != nil {
				a.log.Warn("cannot change what is shared with a group", "err", err)
			}
		}
	}
}

// groupGives is for the user interface: what is shared, and the names of members
// who do not get it yet.
func (a *App) groupGives(g news.Group) (gives map[string]string, without []string) {
	x := a.groupShares(g.Name)
	without = []string{}
	if len(x.Gives) > 0 {
		for _, id := range a.othersIn(g) {
			if !slices.Contains(x.Members, id) {
				without = append(without, a.personName(id))
			}
		}
	}
	return x.Gives, without
}

// giveNewMembers lets those have it too.
func (a *App) giveNewMembers(name string) error {
	g, here := a.news.Group(name)
	if !here || !g.Known {
		return errors.New("this device does not have that group")
	}
	x := a.groupShares(name)
	x.set(a.othersIn(g), g.Changed)
	return a.writeJSON(groupSharesFile(name), x)
}
