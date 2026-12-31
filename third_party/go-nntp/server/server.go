/*
 * The MIT License (MIT)
 *
 * Copyright (c) 2015 Simon Schmidt
 * Copyright (c) 2012-2014  Dustin Sallings <dustin@spy.net>
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in
 * all copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 *
 * <http://www.opensource.org/licenses/mit-license.php>
 *
 *
 * RFC Snippets inside some comments: Copyright (C) The Internet Society (2006).
 */

// Package nntpserver provides everything you need for your own NNTP server.
package nntpserver

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/kothawoc/go-nntp"
)

// An NNTPError is a coded NNTP error message.
type NNTPError struct {
	Code int
	Msg  string
}

// ErrNoSuchGroup is returned for a request for a group that can't be found.
var ErrNoSuchGroup = &NNTPError{411, "No such newsgroup"}

// ErrNoSuchGroup is returned for a request that requires a current
// group when none has been selected.
var ErrNoGroupSelected = &NNTPError{412, "No newsgroup selected"}

// ErrInvalidMessageID is returned when a message is requested that can't be found.
var ErrInvalidMessageID = &NNTPError{430, "No article with that message-id"}

// ErrInvalidArticleNumber is returned when an article is requested that can't be found.
var ErrInvalidArticleNumber = &NNTPError{423, "No article with that number"}

// ErrNoCurrentArticle is returned when a command is executed that
// requires a current article when one has not been selected.
var ErrNoCurrentArticle = &NNTPError{420, "Current article number is invalid"}

// ErrNoNextArticle is returned when LAST or NEXT reaches the end of its iteration
var ErrNoNextArticle = &NNTPError{421, "No next article to retrieve"}

// ErrNoPreviousArticle is returned when LAST or NEXT reaches the end of its iteration
var ErrNoPreviousArticle = &NNTPError{422, "No previous article to retrieve"}

// ErrUnknownCommand is returned for unknown comands.
var ErrUnknownCommand = &NNTPError{500, "Unknown command"}

// ErrSyntax is returned when a command can't be parsed.
var ErrSyntax = &NNTPError{501, "not supported, or syntax error"}

// ErrPostingNotPermitted is returned as the response to an attempt to
// post an article where posting is not permitted.
var ErrPostingNotPermitted = &NNTPError{440, "Posting not permitted"}

// ErrPostingFailed is returned when an attempt to post an article fails.
var ErrPostingFailed = &NNTPError{441, "posting failed"}

// ErrNotWanted is returned when an attempt to ihave an article is
// rejected due the server not wanting the article.
var ErrNotWanted = &NNTPError{435, "Article not wanted"}

// ErrIHaveNopPossible is the same as ErrIHaveFailed, except the text.
// ErrIHaveNopPossible is returned when an attempt to ihave an article fails
// BEFORE the transfer of the article.
var ErrIHaveNotPossible = &NNTPError{436, "Transfer not possible; try again later"}

// ErrIHaveFailed is returned when an attempt to ihave an article fails
// AFTER the transfer of the article.
var ErrIHaveFailed = &NNTPError{436, "Transfer failed; try again later"}

// ErrIHaveRejected is returned when an attempt to ihave an article is
// rejected due the server not wanting the article.
var ErrIHaveRejected = &NNTPError{437, "Transfer rejected; do not retry"}

// ErrAuthRequired is returned to indicate authentication is required
// to proceed.
var ErrAuthRequired = &NNTPError{450, "authorization required"}

// ErrAuthRejected is returned for invalid authentication.
var ErrAuthRejected = &NNTPError{481, "authentication failed"}

// ErrNotAuthenticated is returned when a command is issued that requires
// authentication, but authentication was not provided.
var ErrNotAuthenticated = &NNTPError{480, "authentication required"}

// Handler is a low-level protocol handler
type Handler func(args []string, s *session, c *textproto.Conn) error

// A NumberedArticle provides local sequence numbers to articles When
// listing articles in a group.
// The article needs no Body. Its Header may have only what an overview shows;
// Partial says so.
type NumberedArticle struct {
	Num     int64
	Article *nntp.Article
	Partial bool
}

// The Backend that provides the things and does the stuff.
type Backend interface {
	// gets a list of NNTP newsgroups.
	ListGroups(session map[string]string) (<-chan *nntp.Group, error)
	GetGroup(session map[string]string, name string) (*nntp.Group, error)
	// DONE: Add a way for Article Downloading without group select
	// if not to implement DO: return nil, ErrNoGroupSelected
	GetArticleWithNoGroup(session map[string]string, id string) (*nntp.Article, error)
	GetArticle(session map[string]string, group *nntp.Group, id string) (*nntp.Article, error)
	// old: GetArticles(group *nntp.Group, from, to int64) ([]NumberedArticle, error)
	// channels are more suitable for large scale
	GetArticles(session map[string]string, group *nntp.Group, from, to int64) (<-chan NumberedArticle, error)
	Authorized(session map[string]string) bool
	// Authenticate and optionally swap out the backend for this session.
	// You may return nil to continue using the same backend.
	Authenticate(session map[string]string, user, pass string) (Backend, error)
	AllowPost(session map[string]string) bool
	Post(session map[string]string, article *nntp.Article) error
}

// An optional Interface Backend-objects may provide.
//
// This interface provides functions used in the IHAVE command.
// If this interface is not provided by a backend, the server falls back to
// similar functions from the required core interface.
type BackendIHave interface {
	// This method is like the Post(article *nntp.Article)-method except that it is executed
	// on the IHAVE command instead of on the POST command. IHave is required to return
	// ErrIHaveFailed or ErrIHaveRejected instead of the ErrPostingFailed error (otherwise
	// the server will missbehave)
	//
	// If BackendIHave is not provided, the server will use the Post-method with
	// any ErrPostingFailed-result being replaced by ErrIHaveFailed automatically.
	IHave(session map[string]string, id string, article *nntp.Article) error

	// This method will tell the server frontent, and thus, the client, wether the server should
	// accept the Article or not.
	// If the article is wanted and should be transfered, nil should be returned.
	// If it is clear, IHAVE would reject, ErrNotWanted should be returned.
	// If it is clear, IHAVE would fail, ErrIHaveNotPossible should be returned.
	//
	// If BackendIHave is not provided, the server will use the method
	// GetArticleWithNoGroup-method to determine.
	IHaveWantArticle(session map[string]string, id string) error
}

// An optional Interface Backend-objects may provide.
//
// This interface provides an alternative version of "ListGroups"
// which gives the Backend developer the opportunity to improve
// both performance and efficiency of the LIST ACTIVE/LIST NEWSGROUPS
// command.
type BackendListWildMat interface {
	// This function will be called instead of ListGroups, if the
	// WildMat parameter is given. The implementor must return at
	// least all groups, that matches the given pattern.
	ListGroupsWildMat(session map[string]string, pattern *WildMat) (<-chan *nntp.Group, error)
}

// BackendNewGroups may be provided to list groups that are new since a time.
type BackendNewGroups interface {
	NewGroups(session map[string]string, since time.Time) (<-chan *nntp.Group, error)
}

type IdGenerator interface {
	GenID() string
}

type ClientSession map[string]string

type session struct {
	server        *Server
	backend       Backend
	idGenerator   IdGenerator
	group         *nntp.Group
	number        int64
	beIhave       BackendIHave
	beWildMat     BackendListWildMat
	clientSession ClientSession
	user          string // of AUTHINFO USER, until the password comes
}

func (s *session) setBackend(backend Backend) {
	s.backend = backend
	s.beIhave, _ = backend.(BackendIHave)
	s.beWildMat, _ = backend.(BackendListWildMat)
}

// The Server handle.
type Server struct {
	// Handlers are dispatched by command name.
	Handlers map[string]Handler
	// The backend (your code) that provides data
	Backend Backend
	// The Id Generator (your code) that provides Article IDs
	IdGenerator IdGenerator
	// Limit is how many bytes a client may send for one command, with what it
	// posts. 0 is no limit.
	Limit int64
}

// limited ends the connection when too much is sent for one command.
type limited struct {
	io.ReadWriteCloser
	most, left int64
}

func (l *limited) Read(b []byte) (int, error) {
	if l.most > 0 {
		if l.left <= 0 {
			return 0, io.ErrUnexpectedEOF
		}
		b = b[:min(int64(len(b)), l.left)]
	}
	n, err := l.ReadWriteCloser.Read(b)
	l.left -= int64(n)
	return n, err
}

// NewServer builds a new server handle request to a backend.
func NewServer(backend Backend, idGenerator IdGenerator) *Server {
	rv := Server{
		Handlers:    make(map[string]Handler),
		Backend:     backend,
		IdGenerator: idGenerator,
	}
	rv.Handlers[""] = handleDefault
	rv.Handlers["quit"] = handleQuit
	rv.Handlers["group"] = handleGroup
	rv.Handlers["list"] = handleList
	rv.Handlers["head"] = handleHead
	rv.Handlers["body"] = handleBody
	rv.Handlers["article"] = handleArticle
	rv.Handlers["post"] = handlePost
	if _, ok := backend.(BackendIHave); ok {
		rv.Handlers["ihave"] = handleIHave
		rv.Handlers["check"] = handleCheck
		rv.Handlers["takethis"] = handleTakethis
	}
	rv.Handlers["capabilities"] = handleCap
	rv.Handlers["mode"] = handleMode
	rv.Handlers["authinfo"] = handleAuthInfo
	rv.Handlers["newgroups"] = handleNewGroups
	rv.Handlers["over"] = handleOver
	rv.Handlers["xover"] = handleOver
	rv.Handlers["hdr"] = handleHdr
	rv.Handlers["xhdr"] = handleXhdr
	rv.Handlers["listgroup"] = handleListgroup
	rv.Handlers["last"] = handleLast
	rv.Handlers["next"] = handleNext
	rv.Handlers["stat"] = handleStat
	rv.Handlers["help"] = handleHelp
	rv.Handlers["date"] = handleDate
	return &rv
}

func (e *NNTPError) Error() string {
	return fmt.Sprintf("%d %s", e.Code, e.Msg)
}

func (s *session) dispatchCommand(cmd string, args []string,
	c *textproto.Conn) (err error) {

	cmd = strings.ToLower(cmd)
	switch cmd {
	case "authinfo", "capabilities", "date", "help", "mode", "quit":
	default:
		if !s.backend.Authorized(s.clientSession) {
			return ErrNotAuthenticated
		}
	}
	handler, found := s.server.Handlers[cmd]
	if !found {
		handler, found = s.server.Handlers[""]
		if !found {
			panic("No default handler.")
		}
	}
	return handler(args, s, c)
}

// Process an NNTP session.
func (s *Server) Process(tc io.ReadWriteCloser, clientSession ClientSession) {
	defer tc.Close()
	lim := &limited{tc, s.Limit, s.Limit}
	c := textproto.NewConn(lim)

	if s.Backend == nil {
		panic("no backend set")
	}
	sess := &session{
		server:        s,
		idGenerator:   s.IdGenerator,
		clientSession: clientSession,
	}
	sess.setBackend(s.Backend)

	c.PrintfLine("200 Hello!")
	for {
		lim.left = lim.most
		l, err := c.ReadLine()
		if err != nil {
			return
		}
		cmd := strings.Fields(l)
		if len(cmd) == 0 {
			if c.PrintfLine("%s", ErrUnknownCommand) != nil {
				return
			}
			continue
		}
		err = sess.dispatchCommand(cmd[0], cmd[1:], c)
		if nerr, ok := err.(*NNTPError); ok {
			err = c.PrintfLine("%s", nerr)
		}
		if err != nil {
			return
		}
	}
}

func parseRange(spec string) (low, high int64) {
	if spec == "" {
		return 0, math.MaxInt64
	}
	from, to, isRange := strings.Cut(spec, "-")
	l, err := strconv.ParseInt(from, 10, 64)
	if err != nil {
		return 1, 0 // nothing
	}
	if !isRange {
		return l, l
	}
	if to == "" {
		return l, math.MaxInt64
	}
	h, err := strconv.ParseInt(to, 10, 64)
	if err != nil {
		return 1, 0
	}
	return l, h
}

// clean keeps a header field in one column of one line.
var clean = strings.NewReplacer("\r\n", "", "\r", " ", "\n", " ", "\t", " ", "\x00", " ").Replace

func overview(w io.Writer, num int64, a *nntp.Article) {
	fmt.Fprintf(w, "%d", num)
	for _, h := range []string{"Subject", "From", "Date", "Message-Id", "References"} {
		fmt.Fprintf(w, "\t%s", clean(a.Header.Get(h)))
	}
	fmt.Fprintf(w, "\t%s\t%s\n", field(a, ":bytes"), field(a, ":lines"))
}

func field(a *nntp.Article, name string) string {
	switch strings.ToLower(name) {
	case ":bytes":
		return strconv.Itoa(a.Bytes)
	case ":lines":
		if a.Lines < 0 {
			return "" // not known
		}
		return strconv.Itoa(a.Lines)
	}
	return clean(a.Header.Get(name))
}

// inOverview are the fields that articles in a list always have.
func inOverview(name string) bool {
	switch textproto.CanonicalMIMEHeaderKey(name) {
	case "Subject", "From", "Date", "Message-Id", "References", ":bytes", ":lines", ":Bytes", ":Lines":
		return true
	}
	return false
}

// list calls f for the articles of a range or for a single one, after the first
// line of the answer.
func (s *session) list(spec string, c *textproto.Conn, first string, f func(io.Writer, NumberedArticle)) error {
	var one NumberedArticle
	var more <-chan NumberedArticle
	if _, byID := analiyzeArticleID(spec); spec == "" || byID {
		args := []string{spec}
		if spec == "" {
			args = nil
		}
		n, a, err := s.getArticle(args)
		if err != nil {
			return err
		}
		if byID {
			n = 0
		}
		one = NumberedArticle{Num: n, Article: a}
	} else {
		if s.group == nil {
			return ErrNoGroupSelected
		}
		from, to := parseRange(spec)
		var err error
		if more, err = s.backend.GetArticles(s.clientSession, s.group, from, to); err != nil {
			return err
		}
		var ok bool
		if one, ok = <-more; !ok {
			return ErrInvalidArticleNumber
		}
	}
	c.PrintfLine("%s", first)
	dw := newLines(c)
	defer dw.Close()
	f(dw, one)
	if more != nil {
		for a := range more {
			f(dw, a)
		}
	}
	return nil
}

/*
Indicating capability: READER

Syntax

	LISTGROUP [group [range]]

Responses

	211 number low high group     Article numbers follow (multi-line)
	411                           No such newsgroup
	412                           No newsgroup selected [1]

Parameters

	group     Name of newsgroup
	range     Range of articles to report
	number    Estimated number of articles in the group
	low       Reported low water mark
	high      Reported high water mark

[1] The 412 response can only occur if no group has been specified.
*/
func handleListgroup(args []string, s *session, c *textproto.Conn) error {
	if len(args) > 0 {
		grp, err := s.backend.GetGroup(s.clientSession, args[0])
		if err != nil {
			return err
		}
		s.group = grp
	}
	if s.group == nil {
		return ErrNoGroupSelected
	}
	s.first()
	spec := ""
	if len(args) > 1 {
		spec = args[1]
	}
	from, to := parseRange(spec)
	articles, err := s.backend.GetArticles(s.clientSession, s.group, from, to)
	if err != nil {
		return err
	}
	c.PrintfLine("211 %d %d %d %s", s.group.Count, s.group.Low, s.group.High, s.group.Name)
	dw := newLines(c)
	defer dw.Close()
	for a := range articles {
		fmt.Fprintf(dw, "%d\n", a.Num)
	}
	return nil
}

// first makes the first article of the group the current one.
func (s *session) first() {
	s.number = -1
	if s.group.Count > 0 {
		s.number = s.group.Low
	}
}

/*
Indicating capability: OVER

   Syntax
     OVER message-id
     OVER range
     OVER

   Responses

   First form (message-id specified)
     224    Overview information follows (multi-line)
     430    No article with that message-id

   Second form (range specified)
     224    Overview information follows (multi-line)
     412    No newsgroup selected
     423    No articles in that range

   Third form (current article number used)
     224    Overview information follows (multi-line)
     412    No newsgroup selected
     420    Current article number is invalid

   Parameters
     range         Number(s) of articles
     message-id    Message-id of article
*/
/*
   "0" or article number (see below)
   Subject header content
   From header content
   Date header content
   Message-ID header content
   References header content
   :bytes metadata item
   :lines metadata item
*/
func handleOver(args []string, s *session, c *textproto.Conn) error {
	spec := ""
	if len(args) > 0 {
		spec = args[0]
	}
	return s.list(spec, c, "224 Overview information follows", func(w io.Writer, a NumberedArticle) {
		overview(w, a.Num, a.Article)
	})
}

/*
Indicating capability: OVER

Syntax

	LIST OVERVIEW.FMT

Responses

	215    Information follows (multi-line)
*/
func handleListOverviewFmt(c *textproto.Conn) error {
	c.PrintfLine("215 Information follows")
	dw := newLines(c)
	defer dw.Close()
	_, err := io.WriteString(dw, "Subject:\nFrom:\nDate:\nMessage-ID:\nReferences:\n:bytes\n:lines\n")
	return err
}

/*
Indicating capability: HDR

Syntax

	HDR field message-id
	HDR field range
	HDR field

# Responses

First form (message-id specified)

	225    Headers follow (multi-line)
	430    No article with that message-id

Second form (range specified)

	225    Headers follow (multi-line)
	412    No newsgroup selected
	423    No articles in that range

Third form (current article number used)

	225    Headers follow (multi-line)
	412    No newsgroup selected
	420    Current article number is invalid

Parameters

	field         Name of field
	range         Number(s) of articles
	message-id    Message-id of article
*/
func handleHdr(args []string, s *session, c *textproto.Conn) error {
	return s.headers(args, c, "225 Headers follow")
}

func handleXhdr(args []string, s *session, c *textproto.Conn) error {
	return s.headers(args, c, "221 Headers follow") // RFC 2980
}

func (s *session) headers(args []string, c *textproto.Conn, first string) error {
	if len(args) == 0 {
		return ErrSyntax
	}
	name, spec := args[0], ""
	if len(args) > 1 {
		spec = args[1]
	}
	return s.list(spec, c, first, func(w io.Writer, a NumberedArticle) {
		if a.Partial && !inOverview(name) {
			whole, err := s.backend.GetArticle(s.clientSession, s.group, fmt.Sprint(a.Num))
			if err != nil || whole == nil {
				return // deleted just now
			}
			a.Article = whole
		}
		fmt.Fprintf(w, "%d %s\n", a.Num, field(a.Article, name))
	})
}

/*
Indicating capability: HDR

Syntax

	LIST HEADERS [MSGID|RANGE]

Responses

	215    Field list follows (multi-line)

Parameters

	MSGID    Requests list for access by message-id
	RANGE    Requests list for access by range
*/
func handleListHeaders(c *textproto.Conn) error {
	c.PrintfLine("215 Field list follows")
	dw := newLines(c)
	defer dw.Close()
	_, err := io.WriteString(dw, ":\n:bytes\n:lines\n")
	return err
}

/*
Indicating capability: LIST

Syntax

	LIST [keyword [wildmat|argument]]

Responses

	215    Information follows (multi-line)

Parameters

	keyword     Information requested [1]
	argument    Specific to keyword
	wildmat     Groups of interest

[1] If no keyword is provided, it defaults to ACTIVE.

Example of LIST with the ACTIVE keyword and wildmat:

	[C] LIST ACTIVE misc.*
	[S] 215 list of newsgroups follows
	[S] misc.test 3002322 3000234 y
	[S] .
*/
func handleList(args []string, s *session, c *textproto.Conn) error {
	ltype := "active"
	var wildmat *WildMat
	wildmat = nil
	if len(args) > 0 {
		ltype = strings.ToLower(args[0])
	}

	switch ltype {
	case "overview.fmt":
		return handleListOverviewFmt(c)
	case "headers":
		return handleListHeaders(c)
	case "active", "newsgroups":
	default:
		return ErrSyntax
	}

	if len(args) > 1 {
		wildmat = ParseWildMat(args[1])
		e := wildmat.Compile()
		if e != nil {
			return ErrSyntax
		}
	}
	var err error
	var groups <-chan *nntp.Group

	if wildmat != nil && s.beWildMat != nil {
		groups, err = s.beWildMat.ListGroupsWildMat(s.clientSession, wildmat)
	} else {
		groups, err = s.backend.ListGroups(s.clientSession)
	}
	if err != nil {
		return err
	}
	c.PrintfLine("215 list of newsgroups follows")
	dw := newLines(c)
	defer dw.Close()
	for g := range groups {
		if wildmat != nil {
			if !wildmat.Match(g.Name) {
				continue
			}
		}
		switch ltype {
		case "active":
			fmt.Fprintf(dw, "%s %d %d %v\r\n",
				g.Name, g.High, g.Low, g.Posting)
		case "newsgroups":
			fmt.Fprintf(dw, "%s\t%s\r\n", g.Name, clean(g.Description))
		}
	}

	return nil
}

/*
Indicating capability: READER

Syntax

	NEWGROUPS date time [GMT]

Responses

	231    List of new newsgroups follows (multi-line)

Parameters

	date    Date in yymmdd or yyyymmdd format
	time    Time in hhmmss format

>>Description<<

This command returns a list of newsgroups created on the server since
the specified date and time. The results are in the same format as
the LIST ACTIVE command (see Section 7.6.3).  However, they MAY
include groups not available on the server (and so not returned by
LIST ACTIVE) and MAY omit groups for which the creation date is not
available.
*/
func handleNewGroups(args []string, s *session, c *textproto.Conn) error {
	if len(args) < 2 {
		return ErrSyntax
	}
	layout := "20060102150405"
	if len(args[0]) == 6 {
		layout = layout[2:]
	}
	// Without GMT it is the time of the server.
	where := time.Local
	if len(args) > 2 {
		where = time.UTC
	}
	since, err := time.ParseInLocation(layout, args[0]+args[1], where)
	if err != nil {
		return ErrSyntax
	}
	var groups <-chan *nntp.Group
	if b, ok := s.backend.(BackendNewGroups); ok {
		if groups, err = b.NewGroups(s.clientSession, since); err != nil {
			return err
		}
	}
	c.PrintfLine("231 list of newsgroups follows")
	dw := newLines(c)
	defer dw.Close()
	if groups != nil {
		for g := range groups {
			fmt.Fprintf(dw, "%s %d %d %v\r\n", g.Name, g.High, g.Low, g.Posting)
		}
	}
	return nil
}

func handleDefault(args []string, s *session, c *textproto.Conn) error {
	return ErrUnknownCommand
}

func handleQuit(args []string, s *session, c *textproto.Conn) error {
	c.PrintfLine("205 bye")
	return io.EOF
}

/*
Indicating capability: READER

Syntax

	GROUP group

Responses

	211 number low high group     Group successfully selected
	411                           No such newsgroup

Parameters

	group     Name of newsgroup
	number    Estimated number of articles in the group
	low       Reported low water mark
	high      Reported high water mark
*/
func handleGroup(args []string, s *session, c *textproto.Conn) error {
	if len(args) < 1 {
		return ErrNoSuchGroup
	}

	group, err := s.backend.GetGroup(s.clientSession, args[0])
	if err != nil {
		return err
	}

	s.group = group
	s.first()

	c.PrintfLine("211 %d %d %d %s",
		group.Count, group.Low, group.High, group.Name)
	return nil
}

/*
	Indicating capability: READER

	Syntax
	  LAST

	Responses
	  223 n message-id    Article found
	  412                 No newsgroup selected
	  420                 Current article number is invalid
	  422                 No previous article in this group

	Parameters
	  n             Article number
	  message-id    Article message-id

Moves the current article pointer to the previous article.
*/
func handleLast(args []string, s *session, c *textproto.Conn) error {
	if s.group == nil {
		return ErrNoGroupSelected
	}
	if s.number < 0 {
		return ErrNoCurrentArticle
	}
	articles, err := s.backend.GetArticles(s.clientSession, s.group, 0, s.number-1)
	if err != nil {
		return err
	}
	var found *NumberedArticle
	for a := range articles {
		if true {
			found = &a
		}
	}
	if found == nil {
		return ErrNoPreviousArticle
	}
	s.number = found.Num
	return c.PrintfLine("223 %d %s", found.Num, found.Article.MessageID())
}

/*
	Indicating capability: READER

	Syntax
	  NEXT

	Responses
	  223 n message-id    Article found
	  412                 No newsgroup selected
	  420                 Current article number is invalid
	  421                 No next article in this group

	Parameters
	  n             Article number
	  message-id    Article message-id

Moves the current article pointer to the next article.
*/
func handleNext(args []string, s *session, c *textproto.Conn) error {
	if s.group == nil {
		return ErrNoGroupSelected
	}
	if s.number < 0 {
		return ErrNoCurrentArticle
	}
	articles, err := s.backend.GetArticles(s.clientSession, s.group, s.number+1, math.MaxInt64)
	if err != nil {
		return err
	}
	var found *NumberedArticle
	for a := range articles {
		if found == nil {
			found = &a
		}
	}
	if found == nil {
		return ErrNoNextArticle
	}
	s.number = found.Num
	return c.PrintfLine("223 %d %s", found.Num, found.Article.MessageID())
}

/*
	Syntax
	  STAT message-id
	  STAT number
	  STAT

	Responses

	First form (message-id specified)
	  223 0|n message-id    Article exists
	  430                   No article with that message-id

	Second form (article number specified)
	  223 n message-id      Article exists
	  412                   No newsgroup selected
	  423                   No article with that number

	Third form (current article number used)
	  223 n message-id      Article exists
	  412                   No newsgroup selected
	  420                   Current article number is invalid

	Parameters
	  number        Requested article number
	  n             Returned article number
	  message-id    Article message-id

If a article number is passed, the server should set the "current article pointer" to it.
*/
func handleStat(args []string, s *session, c *textproto.Conn) error {
	n, article, err := s.getArticle(args)
	if err != nil {
		return err
	}
	return c.PrintfLine("223 %d %s", n, article.MessageID())
}

// getArticle finds what a command is about, and its number: 0 if it was asked for
// by its ID. An article asked for by number becomes the current one.
func (s *session) getArticle(args []string) (int64, *nntp.Article, error) {
	if len(args) > 0 && strings.HasPrefix(args[0], "<") {
		a, err := s.backend.GetArticleWithNoGroup(s.clientSession, args[0])
		if err == nil && a == nil {
			err = ErrInvalidMessageID
		}
		return 0, a, err
	}
	if s.group == nil {
		return 0, nil, ErrNoGroupSelected
	}
	n, missing := s.number, ErrNoCurrentArticle
	if len(args) > 0 {
		var ok bool
		if n, ok = articleIDOrNumber(args[0]); !ok {
			return 0, nil, ErrSyntax
		}
		missing = ErrInvalidArticleNumber
	}
	if n < 0 {
		return 0, nil, missing
	}
	a, err := s.backend.GetArticle(s.clientSession, s.group, fmt.Sprint(n))
	if err == ErrInvalidArticleNumber || err == nil && a == nil {
		return 0, nil, missing
	}
	if err != nil {
		return 0, nil, err
	}
	s.number = n
	return n, a, nil
}

// writeHead writes the header as it is if the backend has given that.
func writeHead(w io.Writer, a *nntp.Article) error {
	if a.Head != nil {
		_, err := w.Write(a.Head)
		return err
	}
	for k, v := range a.Header {
		for _, vv := range v {
			if _, err := fmt.Fprintf(w, "%s: %s\r\n", correctHeader(k), clean(vv)); err != nil {
				return err
			}
		}
	}
	return nil
}

/*
Syntax

	HEAD message-id
	HEAD number
	HEAD

First form (message-id specified)

	221 0|n message-id    Headers follow (multi-line)
	430                   No article with that message-id

Second form (article number specified)

	221 n message-id      Headers follow (multi-line)
	412                   No newsgroup selected
	423                   No article with that number

Third form (current article number used)

	221 n message-id      Headers follow (multi-line)
	412                   No newsgroup selected
	420                   Current article number is invalid
*/
func handleHead(args []string, s *session, c *textproto.Conn) error {
	n, article, err := s.getArticle(args)
	if err != nil {
		return err
	}
	c.PrintfLine("221 %d %s", n, article.MessageID())
	dw := newLines(c)
	defer dw.Close()
	return writeHead(dw, article)
}

/*
Syntax

	BODY message-id
	BODY number
	BODY

# Responses

First form (message-id specified)

	222 0|n message-id    Body follows (multi-line)
	430                   No article with that message-id

Second form (article number specified)

	222 n message-id      Body follows (multi-line)
	412                   No newsgroup selected
	423                   No article with that number

Third form (current article number used)

	222 n message-id      Body follows (multi-line)
	412                   No newsgroup selected
	420                   Current article number is invalid

Parameters

	number        Requested article number
	n             Returned article number
	message-id    Article message-id
*/
func handleBody(args []string, s *session, c *textproto.Conn) error {
	n, article, err := s.getArticle(args)
	if err != nil {
		return err
	}
	c.PrintfLine("222 %d %s", n, article.MessageID())
	dw := newLines(c)
	defer dw.Close()
	_, err = io.Copy(dw, article.Body)
	return err
}

/*
Syntax

	ARTICLE message-id
	ARTICLE number
	ARTICLE

# Responses

First form (message-id specified)

	220 0|n message-id    Article follows (multi-line)
	430                   No article with that message-id

Second form (article number specified)

	220 n message-id      Article follows (multi-line)
	412                   No newsgroup selected
	423                   No article with that number

Third form (current article number used)

	220 n message-id      Article follows (multi-line)
	412                   No newsgroup selected
	420                   Current article number is invalid

Parameters

	number        Requested article number
	n             Returned article number
	message-id    Article message-id
*/
func handleArticle(args []string, s *session, c *textproto.Conn) error {
	n, article, err := s.getArticle(args)
	if err != nil {
		return err
	}
	c.PrintfLine("220 %d %s", n, article.MessageID())
	dw := newLines(c)
	defer dw.Close()
	if err := writeHead(dw, article); err != nil {
		return err
	}
	io.WriteString(dw, "\r\n")
	_, err = io.Copy(dw, article.Body)
	return err
}

/*
Indicating capability: POST

This command MUST NOT be pipelined.

Syntax

	POST

# Responses

Initial responses

	340    Send article to be posted
	440    Posting not permitted

Subsequent responses

	240    Article received OK
	441    Posting failed
*/
func handlePost(args []string, s *session, c *textproto.Conn) error {
	if !s.backend.AllowPost(s.clientSession) {
		return ErrPostingNotPermitted
	}
	c.PrintfLine("340 Go ahead")
	// All of it is read before the answer, or the rest would be taken for commands.
	b, err := io.ReadAll(c.DotReader())
	if err != nil {
		return io.EOF
	}
	r := bufio.NewReader(bytes.NewReader(b))
	var article nntp.Article
	article.Header, err = textproto.NewReader(r).ReadMIMEHeader()
	if err != nil && err != io.EOF {
		return ErrPostingFailed
	}
	if article.Header.Get("Message-ID") == "" && s.idGenerator != nil {
		article.Header.Set("Message-ID", s.idGenerator.GenID())
	}
	article.Body = r
	if err = s.backend.Post(s.clientSession, &article); err != nil {
		return err
	}
	return c.PrintfLine("240 article received OK")
}

/*
Indicating capability: IHAVE

This command MUST NOT be pipelined.

Syntax

	IHAVE message-id

# Responses

Initial responses

	335    Send article to be transferred
	435    Article not wanted
	436    Transfer not possible; try again later

Subsequent responses

	235    Article transferred OK
	436    Transfer failed; try again later
	437    Transfer rejected; do not retry

Parameters

	message-id    Article message-id
*/
func handleIHave(args []string, s *session, c *textproto.Conn) error {
	if len(args) < 1 {
		return ErrSyntax
	}
	if !s.backend.AllowPost(s.clientSession) {
		return ErrNotWanted
	}
	var article *nntp.Article
	var err error

	if s.beIhave != nil {
		goto way_use_beIhave
	}

	// See if we have it.
	article, err = s.backend.GetArticleWithNoGroup(s.clientSession, args[0])
	if article != nil {
		return ErrNotWanted
	}

	c.PrintfLine("335 send it")
	article = &nntp.Article{}
	article.Header, err = c.ReadMIMEHeader()
	if err != nil {
		return ErrIHaveFailed
	}
	article.Body = c.DotReader()
	err = s.backend.Post(s.clientSession, article)
	if err != nil {
		if err == ErrPostingFailed {
			err = ErrIHaveFailed
		}
		return err
	}
	return c.PrintfLine("235 article received OK")

way_use_beIhave:

	// See if we have it.
	err = s.beIhave.IHaveWantArticle(s.clientSession, args[0])
	if err != nil {
		return err
	}

	c.PrintfLine("335 send it")
	article = &nntp.Article{}
	article.Header, err = c.ReadMIMEHeader()
	if err != nil {
		return ErrIHaveFailed
	}
	article.Body = c.DotReader()
	err = s.beIhave.IHave(s.clientSession, args[0], article)
	if err != nil {
		return err
	}
	return c.PrintfLine("235 article received OK")
}

/*
Command from RFC-4644

Syntax

	   CHECK message-id

	Responses
	   238 message-id   Send article to be transferred
	   431 message-id   Transfer not possible; try again later
	   438 message-id   Article not wanted

	Parameters
	   message-id = Article message-id
*/
func handleCheck(args []string, s *session, c *textproto.Conn) error {
	if len(args) < 1 {
		return ErrSyntax
	}
	if !s.backend.AllowPost(s.clientSession) {
		return c.PrintfLine("438 %s", args[0])
	}
	var article *nntp.Article
	var err error

	if s.beIhave != nil {
		goto way_use_beIhave
	}

	// See if we have it.
	article, err = s.backend.GetArticleWithNoGroup(s.clientSession, args[0])
	if article != nil {
		return c.PrintfLine("438 %s", args[0])
	}

	return c.PrintfLine("238 %s", args[0])

way_use_beIhave:

	// See if we have it.
	err = s.beIhave.IHaveWantArticle(s.clientSession, args[0])
	if err != nil {
		return c.PrintfLine("438 %s", args[0])
	}

	return c.PrintfLine("238 %s", args[0])
}

/*
Command from RFC-4644

Syntax

	   TAKETHIS message-id

	Responses
	   239 message-id   Article transferred OK
	   439 message-id   Transfer rejected; do not retry

	Parameters
	   message-id = Article message-id
*/
func handleTakethis(args []string, s *session, c *textproto.Conn) error {
	if len(args) < 1 {
		io.Copy(io.Discard, c.DotReader())
		return c.PrintfLine("501 unknown syntax")
	}
	if !s.backend.AllowPost(s.clientSession) {
		io.Copy(io.Discard, c.DotReader())
		return c.PrintfLine("439 %s", args[0])
	}
	var article *nntp.Article
	var err error

	if s.beIhave != nil {
		goto way_use_beIhave
	}

	// See if we have it.
	article, err = s.backend.GetArticleWithNoGroup(s.clientSession, args[0])
	if article != nil {
		io.Copy(io.Discard, c.DotReader())
		return c.PrintfLine("439 %s", args[0])
	}

	c.PrintfLine("335 send it")
	article = &nntp.Article{}
	article.Header, err = c.ReadMIMEHeader()
	if err != nil {
		io.Copy(io.Discard, c.DotReader())
		return c.PrintfLine("439 %s", args[0])
	}
	article.Body = c.DotReader()
	err = s.backend.Post(s.clientSession, article)
	if err != nil {
		io.Copy(io.Discard, article.Body)
		return c.PrintfLine("439 %s", args[0])
	}
	return c.PrintfLine("239 %s", args[0])

way_use_beIhave:

	// See if we have it.
	err = s.beIhave.IHaveWantArticle(s.clientSession, args[0])
	if err != nil {
		io.Copy(io.Discard, c.DotReader())
		return c.PrintfLine("439 %s", args[0])
	}

	article = &nntp.Article{}
	article.Header, err = c.ReadMIMEHeader()
	if err != nil {
		io.Copy(io.Discard, c.DotReader())
		return c.PrintfLine("439 %s", args[0])
	}
	article.Body = c.DotReader()
	err = s.beIhave.IHave(s.clientSession, args[0], article)
	if err != nil {
		io.Copy(io.Discard, article.Body)
		return c.PrintfLine("439 %s", args[0])
	}
	return c.PrintfLine("239 %s", args[0])
}

/*
Syntax

	HELP

Responses

	100    Help text follows (multi-line)
*/
func handleHelp(args []string, s *session, c *textproto.Conn) error {
	c.PrintfLine("100 Help text follows (multi-line)")
	return newLines(c).Close()
}

/*
Indicating capability: READER

Syntax

	DATE

Responses

	111 yyyymmddhhmmss    Server date and time
*/
func handleDate(args []string, s *session, c *textproto.Conn) error {
	t := time.Now().UTC() // don't leak local time
	Y, M, D := t.Date()
	h, m, z := t.Clock()
	c.PrintfLine("111 %04d%02d%02d%02d%02d%02d", Y, int(M), D, h, m, z)
	return nil
}

func handleCap(args []string, s *session, c *textproto.Conn) error {
	c.PrintfLine("101 Capability list:")
	dw := newLines(c)
	defer dw.Close()
	fmt.Fprintf(dw, "VERSION 2\nREADER\n")
	if !s.backend.Authorized(s.clientSession) {
		fmt.Fprintf(dw, "AUTHINFO USER\n")
	}
	if _, ok := s.server.Handlers["ihave"]; ok {
		fmt.Fprintf(dw, "IHAVE\nSTREAMING\n")
	}
	if s.backend.AllowPost(s.clientSession) {
		fmt.Fprintf(dw, "POST\n")
	}
	fmt.Fprintf(dw, "OVER MSGID\nHDR\nLIST ACTIVE NEWSGROUPS HEADERS OVERVIEW.FMT\n")
	return nil
}

/*
Indicating capability: MODE-READER

This command MUST NOT be pipelined.

Syntax

	MODE READER

Responses

	200    Posting allowed
	201    Posting prohibited
	502    Reading service permanently unavailable [1]

[1] Following a 502 response the server MUST immediately close the

	connection.

From RFC-4644:

Syntax

	MODE STREAM

Responses

	203   Streaming permitted
*/
func handleMode(args []string, s *session, c *textproto.Conn) error {
	arg0 := "reader"
	if len(args) > 0 {
		arg0 = strings.ToLower(args[0])
	}
	switch arg0 {
	case "stream":
		c.PrintfLine("203 Streaming permitted")
	case "reader":
		fallthrough
	default:
		if s.backend.AllowPost(s.clientSession) {
			c.PrintfLine("200 Posting allowed")
		} else {
			c.PrintfLine("201 Posting prohibited")
		}
	}
	return nil
}

/*
Documented outside RFC 3977 --> RFC 4643

	Example of successful AUTHINFO USER:

	   [C] AUTHINFO USER wilma
	   [S] 281 Authentication accepted

	Example of successful AUTHINFO USER/PASS:

	   [C] AUTHINFO USER fred
	   [S] 381 Enter passphrase
	   [C] AUTHINFO PASS flintstone
	   [S] 281 Authentication accepted

	Example of AUTHINFO USER/PASS requiring a security layer:

	   [C] AUTHINFO USER fred@stonecanyon.example.com
	   [S] 483 Encryption or stronger authentication required

	Example of failed AUTHINFO USER/PASS:

	   [C] AUTHINFO USER barney
	   [S] 381 Enter passphrase
	   [C] AUTHINFO PASS flintstone
	   [S] 481 Authentication failed

	Example of AUTHINFO PASS before AUTHINFO USER:

	   [C] AUTHINFO PASS flintstone
	   [S] 482 Authentication commands issued out of sequence
*/
func handleAuthInfo(args []string, s *session, c *textproto.Conn) error {
	if len(args) < 2 {
		return ErrSyntax
	}
	switch strings.ToLower(args[0]) {
	case "user":
		s.user = args[1]
		return c.PrintfLine("381 Enter passphrase")
	case "pass":
		if s.user == "" {
			return c.PrintfLine("482 Authentication commands issued out of sequence")
		}
		user := s.user
		s.user = ""
		b, err := s.backend.Authenticate(s.clientSession, user, strings.Join(args[1:], " "))
		if err != nil {
			return err
		}
		if b != nil {
			s.setBackend(b)
		}
		return c.PrintfLine("281 Authentication accepted")
	}
	return ErrSyntax
}
