package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"personalsync/identity"
)

// Anna reads a post of Carl, whom only Ben knows, and asks him to connect.
func TestAskThroughFriend(t *testing.T) {
	anna, ben, carl := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Carl")
	befriended(t, anna, ben)
	befriended(t, ben, carl)
	g := carl.create(Request{Name: "Hills", Kind: "public"})
	first := carl.post(g, "Who walks?", "")
	ben.sees("Hills")
	ben.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	until(t, "at Ben", func() bool { return ben.reads() != "" })
	anna.sees("Hills")
	anna.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	until(t, "at Anna", func() bool { return anna.reads() != "" })

	// Carl is away, so Ben keeps it.
	for _, l := range carl.node.Friends() {
		l.Close()
	}
	until(t, "away", func() bool { return len(ben.node.Friends()) == 1 })
	anna.call(Request{Do: "person.ask", ID: g, Key: first, Text: "It is Anna, a friend of Ben"})
	until(t, "Ben has it", func() bool { return len(ben.loadPassing()) == 1 && len(anna.loadPassing()) == 0 })
	if s := string(ben.loadPassing()[0].Sealed); strings.Contains(s, "Anna") {
		t.Error("Ben can read it")
	}
	if f := anna.friend(t, "Carl"); !f.Trusted || f.Met || f.Linked {
		t.Errorf("%+v", f)
	}
	ok(t, dialTo(ben, carl))
	carl.hears("the question", "Anna wants to connect", "It is Anna, a friend of Ben")
	if l := carl.state().Asked; len(l) != 1 || l[0].Name != "Anna" || len(carl.state().People) != 1 {
		t.Errorf("%+v", l)
	}
	until(t, "Ben is rid of it", func() bool { return len(ben.loadPassing()) == 0 })
	if dialTo(anna, carl) == nil {
		t.Error("let in before Carl has answered")
	}
	carl.call(Request{Do: "person.answer", ID: anna.me().String(), Yes: true})
	if len(carl.state().Asked) != 0 {
		t.Error("still asks")
	}
	ok(t, dialTo(carl, anna))
	until(t, "cards", func() bool { return anna.friend(t, "Carl").Met && carl.friend(t, "Anna").Met })
}

func TestAskRefused(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	from := anna.Profile.ID
	seal := func(m asking) passing {
		b := mustJSON(m)
		s, err := ben.Profile.ID.Seal(b)
		ok(t, err)
		return passing{ID: "x", To: ben.Profile.ID, Until: time.Now().Add(time.Hour), Sealed: s}
	}
	card, err := anna.myCard(false)
	ok(t, err)
	if ben.takeAsk(from, seal(asking{cardMessage: card, From: from, Time: time.Now(), Sig: make([]byte, 64)})) == nil {
		t.Error("took one that was not signed")
	}
	if ben.takeAsk(from, passing{ID: "x", To: identity.ID{5}, Until: time.Now().Add(time.Hour)}) == nil {
		t.Error("took one that leads nowhere")
	}
	if ben.takeAsk(from, passing{ID: "x", To: ben.Profile.ID, Until: time.Now().Add(-time.Hour)}) == nil {
		t.Error("took an old one")
	}
	for range mostFrom {
		ben.takeAsk(from, passing{ID: "x", To: identity.ID{5}, Until: time.Now().Add(time.Hour)})
	}
	if err := ben.takeAsk(from, seal(asking{})); err == nil || !strings.Contains(err.Error(), "today") {
		t.Error("no limit", err)
	}
	if len(ben.asked()) != 0 {
		t.Error("asks the user")
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
