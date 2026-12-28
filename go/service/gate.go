package service

// access is who a route admits.
type access int

const (
	// Open admits anyone.
	Open access = iota + 1
	// Cookie admits anyone; the route reads and writes the refresh cookie.
	Cookie
	// Optional admits anyone, and carries the caller when a session resolves.
	Optional
	// Session admits a caller with a live session.
	Session
	// Member admits a caller who is a member of the topic the path names.
	Member
)

func (a access) String() string {
	switch a {
	case Open:
		return "Open"
	case Cookie:
		return "Cookie"
	case Optional:
		return "Optional"
	case Session:
		return "Session"
	case Member:
		return "Member"
	}
	return "unknown"
}
