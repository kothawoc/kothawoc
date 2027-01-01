package i18n

import (
	"testing"

	"personalsync/app"
)

func TestNote(t *testing.T) {
	check := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("got %q, not %q", got, want)
		}
	}
	ring := []app.Button{{Key: "answer", Label: "Answer"}, {Key: "1", Label: "Something else"}}
	call := app.Note{Title: "Ann", Text: "Is calling. +12025550123", Buttons: ring}
	if err := Use("de"); err != nil {
		t.Fatal(err)
	}
	n := Note(call)
	check(n.Title, "Ann")
	check(n.Text, "Ruft an. +12025550123")
	check(n.Buttons[0].Label, "Annehmen")
	check(n.Buttons[1].Label, "Something else")
	check(n.ReplyLabel, "Antworten")
	check(ring[0].Label, "Answer") // the core still has its own
	check(Note(app.Note{Text: "Called at 15:04, and was not answered. +1 %1"}).Text, "Hat um 15:04 angerufen, niemand ging ran. +1 %1")
	check(Note(app.Note{Text: "a%2.txt\nIt is with your downloads."}).Text, "a%2.txt\nSie liegt bei deinen Downloads.")
	check(Note(app.Note{Text: "Yes"}).Text, "Yes")
	said := Note(app.Note{Title: "Sent you its clipboard", Text: "9 % left.", Quote: true})
	check(said.Text, "9 % left.")
	if said.Title == "Sent you its clipboard" {
		t.Error("not translated")
	}
	for _, l := range []string{"ar", "es", "fr", "it", "nl", "ru", "zh"} {
		if err := Use(l); err != nil {
			t.Fatal(l, err)
		}
		if n := Note(call); n.Text == call.Text || n.Buttons[0].Label == "Answer" || n.ReplyLabel == "" {
			t.Error(l, n)
		}
	}
	if err := Use("en"); err != nil {
		t.Fatal(err)
	}
	check(Note(call).Text, call.Text)
}
