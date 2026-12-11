package secret

import (
	"errors"
	"fmt"
	"os"
	"strings"

	keyring "github.com/zalando/go-keyring"
)

const (
	Service         = "merhab-mail"
	PasswordEnv     = "MERHAB_MAIL_PASSWORD"
	PasswordHint    = "set MERHAB_MAIL_PASSWORD or run mailauth --set --account <id>"
	OAuthHint       = "run mailauth --login --account <id>"
	purposePassword = "password"
	purposeOAuthRef = "oauth_refresh"
)

func keyName(accountID, purpose string) string {
	return strings.TrimSpace(accountID) + ":" + purpose
}

func Password(accountID, legacyAccount string) (string, error) {
	if v := os.Getenv(PasswordEnv); v != "" {
		return v, nil
	}
	for _, name := range []string{keyName(accountID, purposePassword), strings.TrimSpace(legacyAccount)} {
		if name == "" {
			continue
		}
		v, err := keyring.Get(Service, name)
		if errors.Is(err, keyring.ErrNotFound) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("read keyring: %w", err)
		}
		if strings.TrimSpace(v) != "" {
			return v, nil
		}
	}
	return "", fmt.Errorf("password not found: %s", PasswordHint)
}

func StorePassword(accountID, password string) error {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return fmt.Errorf("account is empty")
	}
	if password == "" {
		return fmt.Errorf("password is empty")
	}
	if err := keyring.Set(Service, keyName(accountID, purposePassword), password); err != nil {
		return fmt.Errorf("write keyring: %w", err)
	}
	return nil
}

func PasswordExists(accountID, legacyAccount string) (bool, error) {
	if os.Getenv(PasswordEnv) != "" {
		return true, nil
	}
	for _, name := range []string{keyName(accountID, purposePassword), strings.TrimSpace(legacyAccount)} {
		if name == "" {
			continue
		}
		v, err := keyring.Get(Service, name)
		if err == nil && strings.TrimSpace(v) != "" {
			return true, nil
		}
	}
	return false, nil
}

func DeletePassword(accountID, legacyAccount string) error {
	for _, name := range []string{keyName(accountID, purposePassword), strings.TrimSpace(legacyAccount)} {
		if name == "" {
			continue
		}
		err := keyring.Delete(Service, name)
		if err == nil || errors.Is(err, keyring.ErrNotFound) {
			continue
		}
		return fmt.Errorf("delete keyring: %w", err)
	}
	return nil
}

func StoreRefreshToken(accountID, token string) error {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return fmt.Errorf("account is empty")
	}
	if strings.TrimSpace(token) == "" {
		return fmt.Errorf("refresh token is empty")
	}
	if err := keyring.Set(Service, keyName(accountID, purposeOAuthRef), token); err != nil {
		return fmt.Errorf("write keyring: %w", err)
	}
	return nil
}

func RefreshToken(accountID string) (string, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return "", fmt.Errorf("account is empty")
	}
	v, err := keyring.Get(Service, keyName(accountID, purposeOAuthRef))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", fmt.Errorf("oauth refresh token not found: %s", OAuthHint)
	}
	if err != nil {
		return "", fmt.Errorf("read keyring: %w", err)
	}
	if strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("oauth refresh token is empty: %s", OAuthHint)
	}
	return v, nil
}

func RefreshTokenExists(accountID string) bool {
	v, err := keyring.Get(Service, keyName(strings.TrimSpace(accountID), purposeOAuthRef))
	return err == nil && strings.TrimSpace(v) != ""
}

func DeleteRefreshToken(accountID string) error {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return fmt.Errorf("account is empty")
	}
	err := keyring.Delete(Service, keyName(accountID, purposeOAuthRef))
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete keyring: %w", err)
	}
	return nil
}
