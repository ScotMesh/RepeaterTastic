// Which meshtasticd releases exist, so the GUI can say when a newer one is out or the one running
// has been withdrawn.

package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// TestedFirmware is the newest meshtasticd this RepeaterTastic was tested with. Newer ones run too.
const TestedFirmware = "2.8.4"

// ReleasesURL lists Meshtastic's firmware releases, newest first.
const ReleasesURL = "https://api.github.com/repos/meshtastic/firmware/releases?per_page=30"

const (
	releasesEvery = 24 * time.Hour
	releasesRetry = time.Hour
	releasesMax   = 8 << 20
)

// FirmwareRelease is one published meshtasticd version.
type FirmwareRelease struct {
	Version    string    `json:"version"` // 2.8.4.518d1da
	Published  time.Time `json:"published"`
	URL        string    `json:"url"`
	Prerelease bool      `json:"prerelease"`
	Revoked    bool      `json:"revoked"`
}

// FirmwareUpdate is what the releases say about the version running.
type FirmwareUpdate struct {
	Available bool             `json:"available"`
	Revoked   bool             `json:"revoked"`  // Meshtastic has withdrawn the running version
	Untested  bool             `json:"untested"` // newer than TestedFirmware
	Latest    *FirmwareRelease `json:"latest,omitempty"`
	Checked   int64            `json:"checked"` // unix ms, 0 = never
	Error     string           `json:"error,omitempty"`
}

// Releases keeps the list of releases, refreshed once a day and cached on disk.
type Releases struct {
	url    string
	path   string // cache file, "" = memory only
	client *http.Client

	mu      sync.Mutex
	list    []FirmwareRelease
	checked time.Time
	lastErr string
}

// NewReleases reads any cached list from dir. Nothing is fetched until Run or Refresh.
func NewReleases(url, dir string) *Releases {
	r := &Releases{url: url, client: &http.Client{Timeout: 30 * time.Second}}
	if dir == "" {
		return r
	}
	r.path = filepath.Join(dir, "meshtasticd-releases.json")
	var c releasesCache
	if b, err := os.ReadFile(r.path); err == nil && json.Unmarshal(b, &c) == nil {
		r.list, r.checked = c.Releases, c.Checked
	}
	return r
}

type releasesCache struct {
	Checked  time.Time         `json:"checked"`
	Releases []FirmwareRelease `json:"releases"`
}

// Run refreshes the list once a day while enabled says to, until ctx ends.
func (r *Releases) Run(ctx context.Context, enabled func() bool) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var tried time.Time
	for {
		select { // the first look waits a minute, out of the way of starting up
		case <-ctx.Done():
			return
		case <-t.C:
		}
		r.mu.Lock()
		due := time.Since(r.checked) >= releasesEvery && time.Since(tried) >= releasesRetry
		r.mu.Unlock()
		if due && enabled() {
			tried = time.Now()
			_ = r.Refresh(ctx) // kept for Update to report
		}
	}
}

// Refresh fetches the list now. A failure keeps the old list.
func (r *Releases) Refresh(ctx context.Context) error {
	list, err := r.fetch(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.lastErr = err.Error()
		return err
	}
	r.list, r.checked, r.lastErr = list, time.Now(), ""
	if r.path == "" {
		return nil
	}
	b, err := json.Marshal(releasesCache{Checked: r.checked, Releases: list})
	if err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

func (r *Releases) fetch(ctx context.Context) ([]FirmwareRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "RepeaterTastic")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't look for meshtasticd updates: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("couldn't look for meshtasticd updates: %s", resp.Status)
	}
	return parseReleases(io.LimitReader(resp.Body, releasesMax))
}

var releaseTagRE = regexp.MustCompile(`^v(\d+\.\d+\.\d+\.[0-9a-f]+)$`)

func parseReleases(body io.Reader) ([]FirmwareRelease, error) {
	var raw []struct {
		Tag        string    `json:"tag_name"`
		Name       string    `json:"name"`
		URL        string    `json:"html_url"`
		Published  time.Time `json:"published_at"`
		Draft      bool      `json:"draft"`
		Prerelease bool      `json:"prerelease"`
	}
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("couldn't read the list of meshtasticd releases: %w", err)
	}
	var out []FirmwareRelease
	for _, x := range raw {
		m := releaseTagRE.FindStringSubmatch(x.Tag)
		if m == nil || x.Draft {
			continue
		}
		if !strings.HasPrefix(x.URL, "https://github.com/") {
			x.URL = "" // the GUI makes a link of it
		}
		out = append(out, FirmwareRelease{Version: m[1], Published: x.Published, URL: x.URL, Prerelease: x.Prerelease,
			Revoked: strings.Contains(strings.ToLower(x.Name), "revoked")})
	}
	if len(out) == 0 {
		return nil, errors.New("the list of meshtasticd releases is empty")
	}
	return out, nil
}

// Update says what the known releases mean for version ("" = not known yet).
func (r *Releases) Update(version string) FirmwareUpdate {
	r.mu.Lock()
	defer r.mu.Unlock()
	u := FirmwareUpdate{Error: r.lastErr}
	if !r.checked.IsZero() {
		u.Checked = r.checked.UnixMilli()
	}
	u.Latest = latestRelease(r.list)
	if version == "" {
		return u
	}
	u.Untested = !VersionAtLeast(TestedFirmware, version)
	u.Revoked = revoked(r.list, version)
	if u.Latest != nil {
		newer := !VersionAtLeast(version, u.Latest.Version)
		u.Available = newer || u.Revoked && VersionAtLeast(u.Latest.Version, version)
	}
	return u
}

// latestRelease is the highest version that can host nodes and hasn't been revoked.
func latestRelease(list []FirmwareRelease) *FirmwareRelease {
	var best *FirmwareRelease
	for i := range list {
		x := &list[i]
		if x.Revoked || !VersionAtLeast(x.Version, MinFirmware) {
			continue
		}
		if best == nil || !VersionAtLeast(best.Version, x.Version) ||
			VersionAtLeast(x.Version, best.Version) && x.Published.After(best.Published) {
			best = x
		}
	}
	if best == nil {
		return nil
	}
	c := *best
	return &c
}

// revoked reports whether version was withdrawn. Some packages print no build ("2.8.0"): those
// count only when every build of that version was.
func revoked(list []FirmwareRelease, version string) bool {
	found := false
	for _, x := range list {
		if x.Version != version && !strings.HasPrefix(x.Version, version+".") {
			continue
		}
		if !x.Revoked {
			return false
		}
		found = true
	}
	return found
}
