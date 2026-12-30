package mail

import "errors"

// Server is a local mail server's own store. To use another mail server or
// database, implement this and Tx, and check it with mailtest.Run.
//
// Besides the mail, the store holds links: which file each message and folder
// belongs to, and that file's text when the two last agreed. They are kept in
// the same store so that both change together, or neither does.
type Server interface {
	// Changed receives a value after mail programs have changed something.
	Changed() <-chan struct{}
	// Update runs f while nothing else can change the store. If f fails,
	// everything it did is undone.
	Update(f func(Tx) error) error
	Close() error
}

// ErrName means that the server cannot have a folder of that name.
var ErrName = errors.New("unusable folder name")

// Tx is one update. IDs are the server's own.
type Tx interface {
	// Changes returns the messages that mail programs have added, changed or
	// removed since the last successful Update that called it, including those
	// in renamed folders. Extra ones do no harm.
	Changes() ([]Message, error)
	// Message finds a linked message. It returns nil if there is none.
	Message(key string) (*Message, error)
	// Linked returns the keys of all linked messages.
	Linked() ([]string, error)
	// Folders returns all folders, and removed ones that are still linked.
	Folders() ([]LocalFolder, error)

	Content(id int64) ([]byte, error)
	// Add stores a message in an existing folder.
	Add(s State, content []byte) (id int64, err error)
	SetFlags(id int64, flags []string) error
	Remove(id int64) error
	// Link sets or replaces a message's link.
	Link(id int64, key, synced string) error
	Unlink(key string) error

	// AddFolder creates a folder, and the ones above it.
	AddFolder(f Folder) (id int64, err error)
	SetUses(id int64, uses []string) error
	// RemoveFolder removes an empty folder.
	RemoveFolder(id int64) error
	LinkFolder(id int64, key, synced string) error
	UnlinkFolder(id int64) error
}

// Link says which file something belongs to.
type Link struct {
	Key    string // the file's path; empty if it has no link yet
	Synced string // the file's text when last in step
}

// Message is a message in the server. State.Message is not filled in.
type Message struct {
	ID int64
	Link
	State State
	Gone  bool // removed
}

// LocalFolder is a folder in the server.
type LocalFolder struct {
	ID int64
	Link
	Folder   Folder
	Messages int
	Gone     bool // removed
}
