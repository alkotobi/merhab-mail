package app

import (
	"testing"

	"merhabmail/internal/registry"
)

func TestGoogleTokenManagerCachedByAccountAndClient(t *testing.T) {
	account := registry.Account{
		ID:            "token-cache-" + t.Name(),
		AuthType:      registry.AuthOAuth2,
		OAuthProvider: registry.OAuthGoogle,
		OAuthClientID: "client-1",
	}
	first, err := googleTokenManager(account)
	if err != nil {
		t.Fatal(err)
	}
	second, err := googleTokenManager(account)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("token manager was not reused")
	}
	account.OAuthClientID = "client-2"
	other, err := googleTokenManager(account)
	if err != nil {
		t.Fatal(err)
	}
	if other == first {
		t.Fatal("token manager reused across client ids")
	}
}
