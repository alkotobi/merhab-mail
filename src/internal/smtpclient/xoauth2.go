package smtpclient

import (
	"fmt"
	"net/smtp"
)

type xoauth2Auth struct {
	user  string
	token string
}

func XOAUTH2Auth(user, token string) smtp.Auth {
	return &xoauth2Auth{user: user, token: token}
}

func (a *xoauth2Auth) Start(_ *smtp.ServerInfo) (string, []byte, error) {
	resp := []byte(fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", a.user, a.token))
	return "XOAUTH2", resp, nil
}

func (a *xoauth2Auth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return []byte{}, nil
	}
	return nil, nil
}
