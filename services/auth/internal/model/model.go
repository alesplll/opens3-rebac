package model

type UserInfo struct {
	UserId string
	Email  string
}

func (ui UserInfo) GetUserID() string {
	return ui.UserId
}

func (ui UserInfo) GetEmail() string {
	return ui.Email
}

type RefreshIdentity struct {
	UserInfo
	SessionID string
}

func (u RefreshIdentity) GetSessionID() string { return u.SessionID }

// AccessIdentity contains the identity and expiration from a verified access token.
type AccessIdentity struct {
	UserID    string
	ExpiresAt int64
}
