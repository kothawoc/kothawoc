package sign

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"personalsync/identity"
)

const text = "From: Ann <ann@example.org>\r\nTo: bob@example.net,\r\n carol@example.net\r\nSubject: Lunch =?utf-8?q?caf=C3=A9?= tomorrow\r\n" +
	"Date: Wed, 4 Mar 2026 05:06:07 +0200\r\nMessage-ID: <1@example.org>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello  there.\r\n\r\nBye\r\n"

func key(n byte) (ed25519.PrivateKey, identity.ID) {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = n
	k := ed25519.NewKeyFromSeed(seed)
	return k, identity.ID(k.Public().(ed25519.PublicKey))
}

func TestSignature(t *testing.T) {
	k, id := key(1)
	b, err := Sign([]byte(text), k)
	if err != nil {
		t.Fatal(err)
	}
	msg := string(b)
	if !strings.HasSuffix(msg, text) {
		t.Error("signing changed the message")
	}
	if string(Strip(b)) != text {
		t.Error("Strip")
	}
	if again, err := Sign(b, k); err != nil || strings.Count(string(again), Field) != 1 {
		t.Error("signing twice", err)
	}
	check := func(what, m string, ok bool) {
		t.Helper()
		by, at, err := Check([]byte(m))
		if ok && (err != nil || by != id || time.Since(at) > time.Minute) {
			t.Errorf("%s: %v %v", what, by, err)
		}
		if !ok && (err == nil || by != identity.ID{}) {
			t.Errorf("%s: accepted", what)
		}
	}
	sub := func(old, new string) string {
		t.Helper()
		if strings.Count(msg, old) != 1 {
			t.Fatalf("%d of %q", strings.Count(msg, old), old)
		}
		return strings.Replace(msg, old, new, 1)
	}
	const subject = "Subject: Lunch =?utf-8?q?caf=C3=A9?= tomorrow\r\n"

	check("as sent", msg, true)
	check("added by servers", "Return-Path: <x@y>\r\nReceived: from a by b\r\nDKIM-Signature: v=1; a=rsa-sha256; d=example.org; b=x\r\n"+msg, true)
	check("Message-ID replaced", sub("<1@example.org>", "<2@provider>"), true)
	check("folded differently", sub(",\r\n carol", ", carol"), true)
	check("spaces at line ends", sub("Bye\r\n", "Bye \r\n\r\n"), true)
	for _, s := range []string{"[External] ", "[EXT] ", "EXTERNAL: ", "[External Sender] [SPAM] ", "**External** ", "[EXTERNAL]"} {
		check(s, sub(subject, "Subject: "+s+"Lunch =?utf-8?q?caf=C3=A9?= tomorrow\r\n"), true)
	}
	check("subject encoded again", sub(subject, "Subject: =?utf-8?b?W0V4dGVybmFsXSBMdW5jaCBjYWbDqSB0b21vcnJvdw==?=\r\n"), true)

	check("other subject", sub("tomorrow", "today"), false)
	check("other word in brackets", sub("Subject: Lunch", "Subject: [Urgent] Lunch"), false)
	check("body", sub("Bye", "Bye!"), false)
	check("footer", msg+"-- \r\nThis message is confidential.\r\n", false)
	check("sender", sub("Ann <ann@", "Ann <eve@"), false)
	check("second From", "From: eve@example.org\r\n"+msg, false)
	check("second Subject", "Subject: x\r\n"+msg, false)
	check("Reply-To added", "Reply-To: eve@example.org\r\n"+msg, false)
	check("Cc added", "Cc: eve@example.org\r\n"+msg, false)
	check("type", sub("text/plain", "text/html"), false)
	_, other := key(2)
	check("other key", sub(id.Onion()[:40], other.Onion()[:40]), false)
	check("whole other key", strings.Replace(msg, id.Onion(), other.Onion(), 1), false)
	check("no signature", text, false)
	if _, _, err := Check([]byte(text)); !errors.Is(err, ErrNone) {
		t.Error(err)
	}
	if _, _, err := Check([]byte(sub("Bye", "x"))); !errors.Is(err, ErrChanged) {
		t.Error(err)
	}

	// A subject that really starts like this, and a reply to a tagged one.
	for _, s := range []string{"[External] review", "Re: [External] review"} {
		b, err := Sign([]byte(strings.Replace(text, subject, "Subject: "+s+"\r\n", 1)), k)
		if err != nil {
			t.Fatal(err)
		}
		check(s, string(b), true)
		check("tagged again", strings.Replace(string(b), "Subject: ", "Subject: [EXTERNAL] ", 1), true)
	}
}

// Someone else signing properly must be reported as someone else, and leaving
// fields out must not work.
func TestPartialSignature(t *testing.T) {
	k, _ := key(1)
	old := signed
	signed = []string{"From", "To"}
	b, err := Sign([]byte(text), k)
	signed = old
	if err != nil {
		t.Fatal(err)
	}
	if by, _, err := Check(b); err == nil || (by != identity.ID{}) {
		t.Error("accepted a signature without the subject")
	}
}

func FuzzCheck(f *testing.F) {
	k, _ := key(1)
	b, _ := Sign([]byte(text), k)
	f.Add(b)
	f.Fuzz(func(t *testing.T, b []byte) { Check(b); plainSubject(string(b)) })
}
