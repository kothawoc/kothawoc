package account

import (
	"slices"
	"strings"
)

func split(address string) (local, domain string, ok bool) {
	address = strings.ToLower(address)
	i := strings.LastIndex(address, "@")
	if i <= 0 || i == len(address)-1 || strings.ContainsAny(address, " <>\r\n") {
		return "", "", false
	}
	local, domain = address[:i], address[i+1:]
	if domain == "googlemail.com" {
		domain = "gmail.com"
	}
	if domain == "gmail.com" {
		// Dots make no difference there.
		local = strings.ReplaceAll(local, ".", "")
	}
	return local, domain, true
}

// match says how well a configured address fits the one to send from. 0 is
// not at all.
func match(configured, from string) int {
	l, d, ok := split(from)
	cl, cd, ok2 := split(configured)
	if !ok || !ok2 || d != cd {
		return 0
	}
	const exact, whole = 1 << 20, 1
	switch {
	case cl == l:
		return exact
	case cl == "*":
		return whole
	case len(l) > len(cl) && strings.HasPrefix(l, cl) && strings.ContainsRune("+-_=", rune(l[len(cl)])):
		return whole + len(cl) // ann+shop or ann-shop, for ann; the longest wins
	}
	return 0
}

// Own tells whether an address is one of the user's. All those of a domain are not
// enough for that, as colleagues may have others there.
func Own(list []Account, address string) bool {
	return slices.ContainsFunc(list, func(a Account) bool {
		return slices.ContainsFunc(a.Addresses, func(s string) bool { return match(s, address) > 1 })
	})
}

// Choose finds the account to send with, from the From address. If there is
// no account that fits, or several fit equally well, ok is false. likely then has
// the ones worth suggesting first.
func Choose(list []Account, from string) (a Account, ok bool, likely []string) {
	best, n := 0, 0
	for _, c := range list {
		if c.Send.Server == "" {
			continue
		}
		m := 0
		for _, s := range c.Addresses {
			m = max(m, match(s, from))
		}
		if m > best {
			best, n, a = m, 0, c
		}
		if m == best && m > 0 {
			n++
			likely = append(likely, c.Name)
		}
	}
	if n == 1 {
		return a, true, nil
	}
	if best == 0 {
		_, d, _ := split(from)
		for _, c := range list {
			if c.Send.Server != "" && slices.ContainsFunc(c.Addresses, func(s string) bool { _, cd, _ := split(s); return cd == d }) {
				likely = append(likely, c.Name)
			}
		}
	}
	return Account{}, false, likely
}
