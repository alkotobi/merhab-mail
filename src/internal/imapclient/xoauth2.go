package imapclient

import "fmt"

type xoauth2Client struct {
	user  string
	token string
}

func newXOAUTH2Client(user, token string) *xoauth2Client {
	return &xoauth2Client{user: user, token: token}
}

func (a *xoauth2Client) Start() (string, []byte, error) {
	resp := []byte(fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", a.user, a.token))
	return "XOAUTH2", resp, nil
}

func (a *xoauth2Client) Next(challenge []byte) ([]byte, error) {
	// On error challenge, send empty response to finish SASL exchange.
	return []byte{}, nil
}
