package imapserver

import (
	"net"

	"github.com/mjl-/mox/mox-"
)

// ServeConn serves one connection without TLS, and returns when it has ended.
// Added for personalsync, which accepts connections itself.
func ServeConn(conn net.Conn) {
	serve("local", mox.Cid(), nil, conn, false, true, true, false, "")
}
