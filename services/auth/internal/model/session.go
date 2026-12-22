package model

// Session identifies a verified refresh JWT without keeping the bearer token.
type Session struct {
	UserID, Family, TokenID string
	ExpiresAt               int64
}

type SessionAction string

const (
	Start     SessionAction = "start"
	Check     SessionAction = "check"
	Rotate    SessionAction = "rotate"
	Logout    SessionAction = "logout"
	RevokeAll SessionAction = "revoke_all"
)

// SessionChange requires a current token for every operation except Start.
// Next is populated only for Rotate.
type SessionChange struct {
	Action  SessionAction
	Current Session
	Next    Session
}
