package main

import (
	"os"
	"testing"
)

func TestEncryptedEnvironmentValuesRoundTrip(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SECRET_ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	previous := secretAEAD
	defer func() { secretAEAD = previous }()
	if err := initStorage(); err != nil { t.Fatal(err) }
	encrypted, err := encryptValue("do-not-store-in-plaintext")
	if err != nil { t.Fatal(err) }
	if encrypted == "do-not-store-in-plaintext" { t.Fatal("value was not encrypted") }
	plain, err := decryptValue(encrypted)
	if err != nil { t.Fatal(err) }
	if plain != "do-not-store-in-plaintext" { t.Fatalf("round trip got %q", plain) }
}

func TestEncryptionRequiresAKey(t *testing.T) {
	previous := secretAEAD
	secretAEAD = nil
	defer func() { secretAEAD = previous }()
	if _, err := encryptValue("secret"); err == nil { t.Fatal("expected missing key to fail closed") }
}

func TestPersistedStateContainsEncryptedEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SECRET_ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	previous := secretAEAD
	defer func() { secretAEAD = previous }()
	if err := initStorage(); err != nil { t.Fatal(err) }
	oldItems, oldPins, oldUsers, oldFile := items, pins, users, file
	defer func() { items, pins, users, file = oldItems, oldPins, oldUsers, oldFile }()
	file = t.TempDir() + "/state.json"
	items = map[string]*Workload{"one": {ID: "one", Env: map[string]string{"API_KEY": "hidden-value"}}}
	pins, users = map[string]string{}, map[string]User{}
	if err := persistState(); err != nil { t.Fatal(err) }
	raw, err := os.ReadFile(file)
	if err != nil { t.Fatal(err) }
	if string(raw) == "" || contains(string(raw), "hidden-value") { t.Fatal("plaintext secret found in persisted state") }
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ { if s[i:i+len(sub)] == sub { return true } }
	return false
}
