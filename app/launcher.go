package app

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"methotty/config"
	"methotty/platform"
)

// Snapshot lists when opening the page; repainting must not read the disk.
type launcherState struct {
	names   []string
	editing bool
	input   string
}

func validDestination(s string) bool {
	if s == "" || len(s) > 255 || s[0] == '-' {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.-:@", r)) {
			return false
		}
	}
	return true
}

// Only enumerate literal aliases. OpenSSH itself interprets Include, Match,
// keys, jump hosts, etc., and only once the user chooses to connect.
func sshAliases(r io.Reader) ([]string, error) {
	var names []string
	scanner := bufio.NewScanner(io.LimitReader(r, 1<<20))
	for scanner.Scan() {
		line, _, _ := strings.Cut(scanner.Text(), "#")
		line = strings.TrimSpace(line)
		i := strings.IndexAny(line, " \t=")
		if i < 0 || !strings.EqualFold(line[:i], "host") {
			continue
		}
		for _, name := range strings.Fields(strings.TrimLeft(line[i:], " \t=")) {
			if len(name) > 1 && name[0] == '"' && name[len(name)-1] == '"' {
				name = name[1 : len(name)-1]
			}
			if validDestination(name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), scanner.Err()
}

func localAliases() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(home, ".ssh", "config"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return sshAliases(f)
}

func (a *App) openLauncher(page int) {
	var l launcherState
	var err error
	if page == pageProfiles {
		l.names, err = config.Profiles(a.config.BasePath)
	} else {
		l.names, err = localAliases()
	}
	a.settings.launcher = l
	a.openSettingsPage(page, 0)
	if err != nil {
		a.settings.status = err.Error()
	}
}
func (a *App) leaveLauncher() {
	row := settingsProfiles
	if a.settings.page == pageSSH {
		row = settingsSSH
	}
	a.settings.launcher = launcherState{}
	a.openSettingsPage(pageMain, row)
}

func (a *App) launchRows() []settingsRow {
	l := a.settings.launcher
	label := "Copy saved settings as..."
	if a.settings.page == pageSSH {
		label = "Connect to user@host..."
	}
	rows := []settingsRow{{label: label}}
	if l.editing {
		rows[0].value = l.input + "|"
	}
	if a.settings.page == pageProfiles {
		rows = append(rows, settingsRow{label: "Base configuration"})
	}
	for _, name := range l.names {
		value := "Open"
		if a.settings.page == pageProfiles && a.config.Profile == name {
			value = "Active"
		}
		rows = append(rows, settingsRow{label: name, value: value})
	}
	return append(rows, settingsRow{label: "Back (Esc)"})
}

func (a *App) launchKey(ev platform.Event) {
	l := &a.settings.launcher
	switch ev.Key {
	case platform.KeyEscape:
		l.editing = false
		l.input = ""
		a.settings.status = ""
	case platform.KeyEnter:
		a.activateLaunch()
	case platform.KeyBackspace:
		_, n := utf8.DecodeLastRuneInString(l.input)
		l.input = l.input[:len(l.input)-n]
	default:
		if ev.Mods&(platform.ModCtrl|platform.ModAlt|platform.ModSuper) == 0 && len(l.input)+len(ev.Text) <= 255 {
			l.input += ev.Text
		}
	}
}

func (a *App) activateLaunch() {
	l := &a.settings.launcher
	row := a.settings.row
	if row == len(a.launchRows())-1 {
		a.leaveLauncher()
		return
	}
	if row == 0 && !l.editing {
		l.editing = true
		l.input = ""
		a.settings.status = "Enter: confirm  Esc: cancel"
		return
	}
	var err error
	if a.settings.page == pageSSH {
		dest := l.input
		if row > 0 {
			dest = l.names[row-1]
		}
		err = a.connectSSH(dest)
	} else if row == 0 {
		name := l.input
		_, err = config.CopyProfile(a.config.BasePath, a.config.ConfigPath, name)
		if err == nil {
			a.openLauncher(pageProfiles)
			a.selectSettingsRow(2 + slices.Index(a.settings.launcher.names, name))
			a.settings.status = "Profile created. Enter opens a new window."
			return
		}
	} else {
		name := ""
		if row > 1 {
			name = l.names[row-2]
		}
		err = openProfileWindow(a.config.BasePath, name)
		if err == nil {
			a.settings.status = "New window requested."
		}
	}
	if err != nil {
		a.settings.status = err.Error()
	}
}

func openProfileWindow(base, name string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"-config", base}
	if name != "" {
		args = append(args, "-profile", name)
	}
	cmd := exec.Command(exe, args...)
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *App) connectSSH(dest string) error {
	if !validDestination(dest) {
		return fmt.Errorf("expected SSH alias or [user@]host")
	}
	p, err := a.startCommandPane(80, 24, "", "ssh", []string{"--", dest})
	if err != nil {
		return err
	}
	a.settings = settingsMenu{}
	p.connectionTitle = "SSH: " + dest
	a.addTab(p)
	return nil
}
