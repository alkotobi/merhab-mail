package secret

import (
	"errors"
	"fmt"
	"os"

	keyring "github.com/zalando/go-keyring"
)

const (
	Service      = "merhab-mail"
	PasswordEnv  = "MERHAB_MAIL_PASSWORD"
	PasswordHint = "set MERHAB_MAIL_PASSWORD or run mailauth --set"
)

func Password(account string) (string, error) {
	if v := os.Getenv(PasswordEnv); v != "" {
		return v, nil
	}
	v, err := keyring.Get(Service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", fmt.Errorf("password not found: %s", PasswordHint)
	}
	if err != nil {
		return "", fmt.Errorf("read keyring: %w", err)
	}
	if v == "" {
		return "", fmt.Errorf("password is empty: %s", PasswordHint)
	}
	return v, nil
}

func Store(account, password string) error {
	if account == "" {
		return fmt.Errorf("account is empty")
	}
	if password == "" {
		return fmt.Errorf("password is empty")
	}
	if err := keyring.Set(Service, account, password); err != nil {
		return fmt.Errorf("write keyring: %w", err)
	}
	return nil
}

func Exists(account string) (bool, error) {
	if os.Getenv(PasswordEnv) != "" {
		return true, nil
	}
	_, err := keyring.Get(Service, account)
	if err != nil {
		return false, nil
	}
	return true, nil
}
