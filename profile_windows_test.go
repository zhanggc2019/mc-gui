package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestSavedConnections verifies encryption, selective editing, last-used selection and forgetting.
func TestSavedConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "MC GUI", "connection.dat")
	login := Login{Endpoint: "https://minio.example.com:9000", Access: "test-account", Secret: "test-secret-with-special-!@#", Bucket: "demo"}
	other := Login{Endpoint: "http://127.0.0.1:9000", Access: "test-local", Secret: "test-local-secret"}
	var book connectionBook
	first, second := book.remember("", "生产环境", login), book.remember("", "本机", other)
	if err := saveProfile(path, book); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(login.Secret)) || bytes.Contains(data, []byte(login.Endpoint)) {
		t.Fatal("saved connection exposes plaintext")
	}
	got, err := loadProfile(path)
	entry, ok := got.find(first)
	if err != nil || !ok || entry.Login != login || entry.Name != "生产环境" || got.Last != second || len(got.Entries) != 2 {
		t.Fatalf("could not restore the connection list and the last used entry: %v", err)
	}
	login.Secret = "rotated-test-secret"
	book.remember(first, "生产环境（已更新）", login)
	book.forget(second)
	if err := saveProfile(path, book); err != nil {
		t.Fatal(err)
	}
	got, err = loadProfile(path)
	entry, ok = got.find(first)
	if err != nil || !ok || entry.Login != login || len(got.Entries) != 1 || got.Last != first {
		t.Fatalf("could not restore the edited connection independently: %v", err)
	}
	book.forget(first)
	if err := saveProfile(path, book); err != nil {
		t.Fatal(err)
	}
	if _, err := loadProfile(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("forgotten connection remains readable: %v", err)
	}
}
