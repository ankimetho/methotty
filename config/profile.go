package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Profiles are independent INIs. Loading, watching and saving settings all
// use the selected file, never a merged copy of the parent configuration.
func ProfilePath(base, name string) (string, error) {
	if base == "" || len(name) == 0 || len(name) > 80 {
		return "", fmt.Errorf("invalid profile name or configuration path")
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			return "", fmt.Errorf("profile names may contain letters, digits, - and _")
		}
	}
	return filepath.Join(filepath.Dir(base), "profiles", name+".ini"), nil
}

func Profiles(base string) ([]string, error) {
	if base == "" {
		return nil, fmt.Errorf("no configuration path")
	}
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(base), "profiles"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".ini")
		if _, err := ProfilePath(base, name); ok && err == nil && entry.Type().IsRegular() {
			names = append(names, name)
		}
	}
	return names, nil
}

// CreateProfile copies comments and hand-edited options and never replaces
// an existing profile, even if another instance creates it concurrently.
func CreateProfile(base, name string) (string, error) {
	return CopyProfile(base, base, name)
}

// CopyProfile creates a sibling of the other profiles from a saved INI.
func CopyProfile(base, source, name string) (string, error) {
	path, err := ProfilePath(base, name)
	if err != nil {
		return "", err
	}
	if _, err := Load(source); err != nil {
		return "", err
	}
	data, err := os.ReadFile(source)
	if os.IsNotExist(err) {
		data = []byte("[theme]\nname = default\n\n[session]\nrestore = false\n")
	} else if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".profile-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil {
		return "", err
	} else if closeErr != nil {
		return "", closeErr
	}
	return path, os.Link(f.Name(), path)
}
