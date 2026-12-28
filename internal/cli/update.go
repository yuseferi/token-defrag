package cli

import (
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
)

const latestRelease = "https://github.com/yuseferi/token-defrag/releases/latest"

// checkUpdate runs only when the user asks for it. The redirect names the
// newest release, so nothing about this installation needs to be sent.
func checkUpdate(client *http.Client, url, current string, stdout io.Writer) {
	copied := *client
	copied.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := copied.Head(url)
	if err != nil {
		fmt.Fprintln(stdout, "Update check: could not reach GitHub")
		return
	}
	defer response.Body.Close()
	latest, ok := releaseNumber(path.Base(response.Header.Get("Location")))
	if !ok {
		fmt.Fprintln(stdout, "Update check: unexpected reply from GitHub")
		return
	}
	name := fmt.Sprintf("v%d.%d.%d", latest[0], latest[1], latest[2])
	installed, ok := releaseNumber(current)
	switch {
	case !ok:
		fmt.Fprintf(stdout, "Update check: the latest release is %s; this build has no release number\n", name)
	case slices.Compare(latest[:], installed[:]) > 0:
		fmt.Fprintf(stdout, "Update available: %s\n", name)
		fmt.Fprintln(stdout, "  Homebrew: brew update && brew upgrade --cask tokendefrag")
		fmt.Fprintln(stdout, "  Other installs: https://github.com/yuseferi/token-defrag#updating")
	default:
		fmt.Fprintln(stdout, "Update check: you have the latest release")
	}
}

func releaseNumber(version string) (number [3]int, ok bool) {
	n, _ := fmt.Sscanf(strings.TrimPrefix(version, "v"), "%d.%d.%d", &number[0], &number[1], &number[2])
	return number, n == 3
}

func updateClient() *http.Client { return &http.Client{Timeout: 5 * time.Second} }
