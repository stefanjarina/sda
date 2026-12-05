package utils

import (
	"os/exec"
	"runtime"
	"strings"
)

// https://stackoverflow.com/questions/39320371/how-start-web-server-to-open-page-in-browser-in-golang

// OpenURL opens the specified URL in the default browser of the user.
func OpenURL(url string) error {
	wsl := runtime.GOOS != "windows" && runtime.GOOS != "darwin" && isWSL()
	cmd, args := openURLCommand(runtime.GOOS, wsl, url)
	return exec.Command(cmd, args...).Start()
}

// openURLCommand returns the command and arguments that open url in the
// default browser on the given OS. wsl is only consulted for non-Windows,
// non-macOS systems.
//
// On Windows and WSL, `start` treats its first quoted argument as the window
// title, so an explicit empty title is passed before the URL.
func openURLCommand(goos string, wsl bool, url string) (string, []string) {
	switch goos {
	case "windows":
		return "cmd", []string{"/c", "start", "", url}
	case "darwin":
		return "open", []string{url}
	default: // "linux", "freebsd", "openbsd", "netbsd"
		if wsl {
			// Open the URL in the default Windows browser.
			return "cmd.exe", []string{"/c", "start", "", url}
		}
		return "xdg-open", []string{url}
	}
}

// isWSL checks if the Go program is running inside Windows Subsystem for Linux
func isWSL() bool {
	releaseData, err := exec.Command("uname", "-r").Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(releaseData)), "microsoft")
}
