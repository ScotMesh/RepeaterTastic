package nodes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

const releasesJSON = `[
 {"tag_name":"v2.8.4.518d1da","name":"Meshtastic Firmware 2.8.4.518d1da Alpha","prerelease":true,"published_at":"2026-12-27T04:51:35Z","html_url":"https://github.com/meshtastic/firmware/releases/tag/v2.8.4.518d1da"},
 {"tag_name":"v2.8.4.24904d0","name":"Meshtastic Firmware 2.8.4.24904d0 Alpha (Revoked)","prerelease":true,"published_at":"2026-12-24T19:35:39Z","html_url":"javascript:alert(1)"},
 {"tag_name":"v2.8.3.65961e2","name":"Meshtastic Firmware 2.8.3.65961e2 Alpha","prerelease":true,"published_at":"2026-11-30T00:54:48Z"},
 {"tag_name":"v2.8.0.47db0e3","name":"Meshtastic Firmware 2.8.0.47db0e3 Alpha (Revoked)","prerelease":true,"published_at":"2026-09-01T10:56:13Z"},
 {"tag_name":"v2.8.0.7239fe8","name":"Meshtastic Firmware 2.8.0.7239fe8 (Revoked)","prerelease":true,"published_at":"2026-08-30T00:52:23Z"},
 {"tag_name":"nightly","name":"Nightly","published_at":"2026-12-30T00:00:00Z"},
 {"tag_name":"v2.7.26.54e0d8d","name":"Meshtastic Firmware 2.7.26.54e0d8d Beta","published_at":"2026-12-28T11:19:27Z"}
]`

func TestReleasesUpdate(t *testing.T) {
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail {
			http.Error(w, "limit", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(releasesJSON))
	}))
	defer srv.Close()
	dir := t.TempDir()
	r := NewReleases(srv.URL, dir)
	if u := r.Update("2.8.0"); u.Available || u.Revoked || u.Latest != nil || u.Checked != 0 {
		t.Fatalf("before the first check: %+v", u)
	}
	if err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		version                      string
		available, revoked, untested bool
	}{
		{"2.8.4.518d1da", false, false, false},
		{"2.8.4", false, false, false}, // a good build of 2.8.4 exists
		{"2.8.4.24904d0", true, true, false},
		{"2.8.3.65961e2", true, false, false},
		{"2.8.0.47db0e3", true, true, false},
		{"2.8.0", true, true, false}, // every build revoked
		{"2.9.0.abc123", false, false, true},
		{"", false, false, false},
	} {
		u := r.Update(c.version)
		if u.Available != c.available || u.Revoked != c.revoked || u.Untested != c.untested {
			t.Errorf("%q: %+v", c.version, u)
		}
		if u.Latest == nil || u.Latest.Version != "2.8.4.518d1da" {
			t.Errorf("%q: latest %+v", c.version, u.Latest)
		}
	}
	if r.list[1].URL != "" {
		t.Errorf("kept a link that isn't GitHub's: %q", r.list[1].URL)
	}
	fail = true
	if r.Refresh(context.Background()) == nil {
		t.Fatal("a refused check should fail")
	}
	if u := r.Update("2.8.0"); !u.Revoked || u.Error == "" {
		t.Errorf("a failed check should keep the old list and say so: %+v", u)
	}
	if u := NewReleases(srv.URL, dir).Update("2.8.0"); !u.Revoked {
		t.Errorf("not kept across a restart: %+v", u)
	}
}
