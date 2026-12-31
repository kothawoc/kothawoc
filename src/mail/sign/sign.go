// Package sign signs mail with a device key, and checks such signatures.
//
// A signature has the format of DKIM (RFC 6376, with ed25519 from RFC 8463), but
// is in a header field of its own so that mail servers do not try to check it.
// The domain is the device's onion address, which contains the key.
package sign

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-msgauth/dkim"

	"personalsync/identity"
	"personalsync/mail"
)

const (
	// Field is the header field with the signature.
	Field    = "X-Personalsync-Signature"
	dkimName = "DKIM-Signature"
	selector = "device"
)

// signed are the header fields that count. From comes first: what is signed
// then begins with "from:", which nothing else that uses the device key does.
// Message-ID is left out because some providers replace it.
var signed = []string{"From", "To", "Cc", "Reply-To", "Date", "Subject", "Content-Type", "Content-Transfer-Encoding", StatementField}

// posted are those that count in posts. A signature covers either these or the
// ones above, so a mail cannot be passed off as a post, nor the reverse.
var posted = []string{"From", "Newsgroups", "Message-ID", "References", "Control", "Expires", "Date", "Subject", "Content-Type", "Content-Transfer-Encoding", StatementField}

// StatementField is the header field that says whose device made a post or mail.
const StatementField = "X-Personalsync-Device"

// Sign returns the message with a signature added.
func Sign(message []byte, key ed25519.PrivateKey) ([]byte, error) {
	return add(message, key, signed, dkim.CanonicalizationRelaxed)
}

// SignPost does so for a post. Nothing on the way changes the text of those.
func SignPost(post []byte, key ed25519.PrivateKey) ([]byte, error) {
	return add(post, key, posted, dkim.CanonicalizationSimple)
}

func add(message []byte, key ed25519.PrivateKey, signed []string, body dkim.Canonicalization) ([]byte, error) {
	message = Strip(message)
	b, err := prepare(message, signed)
	if err != nil {
		return nil, err
	}
	var id identity.ID
	copy(id[:], key.Public().(ed25519.PublicKey))
	s, err := dkim.NewSigner(&dkim.SignOptions{
		Domain: id.Onion(), Selector: selector, Signer: key, HeaderKeys: signed,
		HeaderCanonicalization: dkim.CanonicalizationRelaxed, BodyCanonicalization: body,
	})
	if err != nil {
		return nil, err
	}
	_, err = s.Write(b)
	if err = errors.Join(err, s.Close()); err != nil {
		return nil, err
	}
	v, ok := strings.CutPrefix(s.Signature(), dkimName+":")
	if !ok {
		return nil, errors.New("unexpected signature format")
	}
	return append([]byte(Field+":"+v), message...), nil
}

// Strip removes signatures.
func Strip(message []byte) []byte {
	fields, body := mail.SplitHeader(message)
	n := len(fields)
	fields = slices.DeleteFunc(fields, func(f string) bool { return mail.FieldIs(f, Field) })
	if len(fields) == n {
		return message
	}
	return mail.JoinHeader(fields, body)
}

// StripAll also removes who the sender is.
func StripAll(message []byte) []byte {
	fields, body := mail.SplitHeader(Strip(message))
	return mail.JoinHeader(slices.DeleteFunc(fields, func(f string) bool { return mail.FieldIs(f, StatementField) }), body)
}

// Statement returns what a mail says about whose device signed it, or "". It
// only counts after Check, which makes sure that it is covered.
func Statement(message []byte) string {
	fields, _ := mail.SplitHeader(message)
	for _, f := range fields {
		if mail.FieldIs(f, StatementField) {
			_, v, _ := strings.Cut(f, ":")
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Mark names a signed message. It is the same for each copy, whatever way that
// came, and "" if it is not signed.
func Mark(message []byte) string {
	fields, _ := mail.SplitHeader(message)
	for _, f := range fields {
		if mail.FieldIs(f, Field) {
			f = strings.Join(strings.Fields(f), "")
			if i := strings.LastIndex(f, ";b="); i >= 0 {
				v, _, _ := strings.Cut(f[i+3:], ";")
				h := sha256.Sum256([]byte(v))
				return hex.EncodeToString(h[:])[:32]
			}
		}
	}
	return ""
}

var (
	// ErrNone means that a message has no signature.
	ErrNone = errors.New("not signed")
	// ErrChanged means that a message is not as it was signed. A mailing
	// list or company mail server that adds a footer also causes this.
	ErrChanged = errors.New("changed after it was signed, or a forgery")
)

// Check returns the device that signed a message, and when. This only shows
// that the owner of that key signed it. Whether that is someone you know is
// for the caller to find out.
func Check(message []byte) (by identity.ID, at time.Time, err error) { return check(message, signed) }

// CheckPost is Check for posts.
func CheckPost(post []byte) (by identity.ID, at time.Time, err error) { return check(post, posted) }

func check(message []byte, signed []string) (by identity.ID, at time.Time, err error) {
	fields, body := mail.SplitHeader(message)
	var signature string
	fields = slices.DeleteFunc(fields, func(f string) bool {
		if mail.FieldIs(f, Field) {
			if signature != "" {
				err = errors.New("more than one signature")
			}
			signature = f
			return true
		}
		return mail.FieldIs(f, dkimName) // the providers'
	})
	if err != nil {
		return by, at, err
	}
	if signature == "" {
		return by, at, ErrNone
	}
	b, err := prepare(mail.JoinHeader(fields, body), signed)
	if err != nil {
		return by, at, err
	}
	_, value, _ := strings.Cut(signature, ":")
	b = append([]byte(dkimName+":"+value), b...)
	list, err := dkim.VerifyWithOptions(bytes.NewReader(b), &dkim.VerifyOptions{MaxVerifications: 1, LookupTXT: func(name string) ([]string, error) {
		onion, ok := strings.CutPrefix(name, selector+"._domainkey.")
		if !ok {
			return nil, errors.New("not a device signature")
		}
		id, err := identity.ParseOnion(onion)
		if err != nil {
			return nil, err
		}
		by = id
		return []string{"k=ed25519; p=" + base64.StdEncoding.EncodeToString(id[:])}, nil
	}})
	if err != nil {
		return identity.ID{}, at, err
	}
	if len(list) != 1 {
		return identity.ID{}, at, errors.New("unusable signature")
	}
	if err := list[0].Err; err != nil {
		return identity.ID{}, at, fmt.Errorf("%w (%v)", ErrChanged, err)
	}
	for _, k := range signed {
		if k == StatementField && !slices.Contains(signed, "Newsgroups") && Statement(message) == "" {
			continue // older mail does not have it
		}
		if !slices.ContainsFunc(list[0].HeaderKeys, func(h string) bool { return strings.EqualFold(h, k) }) {
			return identity.ID{}, at, fmt.Errorf("%s is not covered by the signature", k)
		}
	}
	return by, list[0].Time, nil
}

// prepare makes the copy that is signed or checked: without what gateways add
// to subjects.
func prepare(message []byte, signed []string) ([]byte, error) {
	fields, body := mail.SplitHeader(message)
	seen := map[string]bool{}
	for i, f := range fields {
		for _, k := range signed {
			if !mail.FieldIs(f, k) {
				continue
			}
			// Programs differ in which one they show.
			if seen[k] {
				return nil, fmt.Errorf("more than one %s field", k)
			}
			seen[k] = true
			if k == "Subject" && !slices.Contains(signed, "Newsgroups") {
				_, v, _ := strings.Cut(f, ":")
				fields[i] = "Subject: " + plainSubject(v) + "\r\n"
			}
		}
	}
	if !seen["From"] {
		return nil, errors.New("no From field")
	}
	return mail.JoinHeader(fields, body), nil
}

// tag is what mail gateways are known to put in front of subjects.
var tag = regexp.MustCompile(`(?i)^(\[(ext|extern|external|externe|externo|caution|warning|spam|suspected spam)([ :-]+(e-?mail|mail|sender|message))?\]|` +
	`\*+ ?(ext|external|spam)( (e-?mail|sender))? ?\*+|(external|caution) ?:|\((ext|external)\))[ :-]*`)

func plainSubject(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	if d, err := new(mime.WordDecoder).DecodeHeader(v); err == nil {
		v = strings.Join(strings.Fields(d), " ")
	}
	for {
		s := tag.ReplaceAllString(v, "")
		if s == v {
			return v
		}
		v = s
	}
}
