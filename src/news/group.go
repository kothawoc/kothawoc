// Package news keeps groups and their posts, and passes them on between people
// who are linked. A group belongs to whoever's ID its name starts with. Its owner
// decides who may post and what stays, with signed control messages, which
// every device checks for itself.
package news

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"personalsync/person"
	"personalsync/post"
)

// Values of Settings.
const (
	Public  = "public"  // for everyone, passed on from friend to friend
	Private = "private" // only its members have it, or know of it

	Everyone = "everyone"
	Replies  = "replies" // everyone may answer, Posters may begin
	Named    = "named"   // only Posters
	Owner    = "owner"
)

const (
	mostTitle       = 100
	mostDescription = 2000
	mostPeople      = 1000
	// DefaultDays is how long posts are kept if the owner does not say.
	DefaultDays = 365
	// Forever in place of a number of days keeps them for good.
	Forever = -1
)

// Settings are what the owner decides. They are the text of a "newgroup" message.
type Settings struct {
	Kind        string      `json:"kind"` // cannot be changed
	Title       string      `json:"title"`
	Description string      `json:"description,omitempty"`
	Posting     string      `json:"posting"`
	Posters     []person.ID `json:"posters,omitempty"`
	Members     []person.ID `json:"members,omitempty"` // of a private group
	Days        int         `json:"days"`              // how long posts are kept
	Most        int         `json:"most"`              // bytes in a post
	// WasOpen and Former say who could post earlier. They can still delete what
	// they wrote, also through devices that do not have the post.
	WasOpen bool        `json:"wasOpen,omitempty"`
	Former  []person.ID `json:"former,omitempty"`
}

// After keeps in mind who could post with the old settings.
func (s Settings) After(old Settings) Settings {
	s.WasOpen = old.WasOpen || old.Posting == Everyone || old.Posting == Replies
	s.Former = nil
	for _, p := range slices.Concat(old.Posters, old.Former) {
		if !slices.Contains(s.Posters, p) && !slices.Contains(s.Former, p) && len(s.Former) < mostPeople {
			s.Former = append(s.Former, p)
		}
	}
	return s
}

func (s Settings) check() (Settings, error) {
	if s.Posting == "" {
		s.Posting = Everyone
	}
	if s.Days == 0 {
		s.Days = DefaultDays
	}
	if s.Most == 0 {
		s.Most = post.Most
	}
	s.Title = strings.Join(strings.Fields(s.Title), " ")
	switch {
	case s.Kind != Public && s.Kind != Private:
		return s, errors.New("a group is either public or private")
	case !slices.Contains([]string{Everyone, Replies, Named, Owner}, s.Posting):
		return s, errors.New("unknown rule for who may post")
	case s.Title == "":
		return s, errors.New("the group has no name")
	case len([]rune(s.Title)) > mostTitle || len([]rune(s.Description)) > mostDescription:
		return s, errors.New("the name or description of the group is too long")
	case len(s.Members) > mostPeople || len(s.Posters) > mostPeople || len(s.Former) > mostPeople:
		return s, errors.New("too many people")
	case s.Kind == Public && len(s.Members) > 0:
		return s, errors.New("a public group has no members")
	case s.Days < Forever || s.Most < 1000 || s.Most > post.Most:
		return s, errors.New("impossible limits")
	}
	return s, nil
}

// Text is for the "newgroup" message.
func (s Settings) Text() (string, error) {
	s, err := s.check()
	if err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(s, "", " ")
	return string(b), err
}

func parseSettings(text string) (s Settings, err error) {
	if json.Unmarshal([]byte(text), &s) != nil {
		return s, errors.New("the settings of the group cannot be read")
	}
	return s.check()
}

var plainName = regexp.MustCompile(`^[a-z0-9]+([-_][a-z0-9]+)*$`)

const longestName = 40

// Name puts together the name of a group.
func Name(owner person.ID, name string) (string, error) {
	if len(name) > longestName || !plainName.MatchString(name) {
		return "", errors.New("the short name of a group has only small letters, digits, - and _")
	}
	return owner.String() + "." + name, nil
}

// OwnerOf returns to whom a group belongs, if that is a name of one.
func OwnerOf(group string) (person.ID, bool) {
	who, name, _ := strings.Cut(group, ".")
	id, err := person.Parse(who)
	if err != nil {
		return id, false
	}
	n, err := Name(id, name) // only one way to write it
	return id, err == nil && n == group
}

// Describe reads a group from the message with its settings, as others show it.
func Describe(raw []byte) (Group, post.Post, error) {
	p, err := post.Parse(raw)
	if err != nil {
		return Group{}, p, err
	}
	owner, ok := OwnerOf(p.Group)
	f := strings.Fields(p.Control)
	if !ok || owner != p.Author || len(f) != 2 || !strings.EqualFold(f[0], "newgroup") || f[1] != p.Group {
		return Group{}, p, errors.New("not the settings of a group")
	}
	set, err := parseSettings(p.Text)
	return Group{Name: p.Group, Owner: owner, Settings: set, Known: true, Changed: p.Date}, p, err
}

// Group is one that this device carries.
type Group struct {
	Name     string
	Owner    person.ID
	Settings Settings
	Known    bool // the settings have arrived
	Removed  bool // by its owner
	Changed  time.Time
	High     int64 // the last number given to a post
}

// mayDelete says whether somebody may delete a post that is not here. Whoever
// never could post cannot, or strangers could fill the group with that.
func (g Group) mayDelete(who person.ID) bool {
	if yes, _ := g.MayPost(who); yes || who == g.Owner {
		return true
	}
	return g.Member(who) && (g.Settings.Kind == Private || g.Settings.WasOpen || slices.Contains(g.Settings.Former, who))
}

// MayHavePosted says whether a post by somebody can be right, now or from earlier. Who
// was a member of a private group is not known.
func (g Group) MayHavePosted(who person.ID) bool {
	return g.Settings.Kind == Private || g.mayDelete(who)
}

// Member says whether somebody may see the group.
func (g Group) Member(who person.ID) bool {
	return g.Known && (g.Settings.Kind == Public || who == g.Owner || slices.Contains(g.Settings.Members, who))
}

// MayPost says whether somebody may, and whether only as an answer.
func (g Group) MayPost(who person.ID) (yes, onlyReplies bool) {
	if !g.Known || g.Removed || !g.Member(who) {
		return false, false
	}
	named := who == g.Owner || slices.Contains(g.Settings.Posters, who)
	switch g.Settings.Posting {
	case Everyone:
		return true, false
	case Replies:
		return true, !named
	case Named:
		return named, false
	}
	return who == g.Owner, false
}
