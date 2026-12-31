// Package direct makes a direct path between two devices that already have a
// link, for things that are too much for Tor, such as a picture of the screen.
// It uses WebRTC. Both devices learn each other's internet address by this, and
// so do the servers that are asked, so it is only for when the user agreed.
package direct

import (
	_ "embed"
	"math/rand/v2"
	"net"
	"strings"
)

// Open STUN servers, from https://github.com/pradt2/always-online-stun (MIT).
//
//go:embed stun.txt
var stunList string

const asked = 3 // servers for each path, as one may be gone

// pick chooses n servers at random, each of somebody else, so that none sees
// every path that is made.
func pick(n int) (out []string) {
	l := strings.Fields(stunList)
	seen := map[string]bool{}
	for _, i := range rand.Perm(len(l)) {
		if len(out) == n {
			break
		}
		if o := owner(l[i]); !seen[o] {
			seen[o] = true
			out = append(out, l[i])
		}
	}
	return out
}

// owner is about who runs a server: the last two parts of its name.
func owner(server string) string {
	host, _, err := net.SplitHostPort(server)
	if err != nil {
		host = server
	}
	p := strings.Split(strings.ToLower(host), ".")
	return strings.Join(p[max(0, len(p)-2):], ".")
}
