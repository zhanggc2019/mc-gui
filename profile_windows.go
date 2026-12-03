package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type savedConnection struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Login Login  `json:"login"`
}

type connectionBook struct {
	Last    string            `json:"last"`
	Entries []savedConnection `json:"connections"`
}

// find returns a named saved connection by its stable ID.
func (b connectionBook) find(id string) (savedConnection, bool) {
	i := slices.IndexFunc(b.Entries, func(entry savedConnection) bool { return entry.ID == id })
	if i < 0 {
		return savedConnection{}, false
	}
	return b.Entries[i], true
}

// remember updates a selected connection or saves a new one and marks it as last used.
func (b *connectionBook) remember(id, name string, login Login) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = login.Endpoint
	}
	for i, entry := range b.Entries {
		sameAddress := entry.Login.Endpoint == login.Endpoint && entry.Login.Access == login.Access && entry.Login.Bucket == login.Bucket
		if entry.ID == id || (id == "" && sameAddress) {
			b.Entries[i] = savedConnection{ID: entry.ID, Name: name, Login: login}
			b.Last = entry.ID
			return entry.ID
		}
	}
	id = rand.Text()
	b.Entries = append(b.Entries, savedConnection{ID: id, Name: name, Login: login})
	b.Last = id
	return id
}

// forget removes only the selected connection and clears auto-connect if it was last used.
func (b *connectionBook) forget(id string) {
	b.Entries = slices.DeleteFunc(b.Entries, func(entry savedConnection) bool { return entry.ID == id })
	if b.Last == id {
		b.Last = ""
	}
}

// profilePath locates the saved connection for the current Windows account.
func profilePath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "MC GUI", "connection.dat"), nil
}

// loadProfile decrypts the saved connection using the current Windows user.
func loadProfile(path string) (connectionBook, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return connectionBook{}, err
	}
	plain, err := protectProfile(data, false)
	if err != nil {
		return connectionBook{}, err
	}
	defer clear(plain)
	var book connectionBook
	err = json.Unmarshal(plain, &book)
	return book, err
}

// saveProfile encrypts every connection and atomically replaces their on-disk list.
func saveProfile(path string, book connectionBook) error {
	if len(book.Entries) == 0 {
		return forgetProfile(path)
	}
	plain, err := json.Marshal(book)
	if err != nil {
		return err
	}
	defer clear(plain)
	data, err := protectProfile(plain, true)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, "connection-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(data)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// forgetProfile removes the encrypted connection and accepts an already-empty store.
func forgetProfile(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// protectProfile calls Windows DPAPI without machine-wide key access or OS prompts.
func protectProfile(data []byte, encrypt bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 1<<20 {
		return nil, errors.New("连接配置的长度无效。")
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	} else {
		err = windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	result := unsafe.Slice(output.Data, output.Size)
	defer clear(result)
	return append([]byte(nil), result...), nil
}
